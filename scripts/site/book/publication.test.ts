import { expect, test } from "bun:test";
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { tmpdir } from "node:os";
import { spawnSync } from "node:child_process";

const ROOT = resolve(import.meta.dir, "../../..");
const workflow = Bun.YAML.parse(readFileSync(join(ROOT, ".github/workflows/book.yml"), "utf8")) as any;
const { build, deploy } = workflow.jobs;
const step = (id: string) => deploy.steps.find((s: { id?: string }) => s.id === id);
const action = (steps: any[], name: string) => steps.find((s) => s.uses?.startsWith(`${name}@`));
function execute(args: string[], cwd: string, env: NodeJS.ProcessEnv = {}) {
	return spawnSync(args[0]!, args.slice(1), { cwd, env: { ...process.env, ...env }, encoding: "utf8" });
}
function scratch(run: (dir: string) => void) {
	const dir = mkdtempSync(join(tmpdir(), "tsuri-publication-test-"));
	try { run(dir); } finally { rmSync(dir, { recursive: true, force: true }); }
}

// Evaluate the workflow's restricted condition without importing arbitrary expressions.
function canPublish(rule: string, repository: string, ref: string, event: string) {
	const actual = { repository, ref, event_name: event } as Record<string, string>;
	const expr = rule.replace(/github\.(\w+) == '([^']+)'/g, (_, key, value) => (actual[key] === value ? "true" : "false"));
	expect(expr).toMatch(/^(?:true|false|&&|\|\||[()\s])+$/);
	return Function(`return ${expr}`)();
}

test("fork pull requests build read-only; only canonical master push and dispatch can publish", () => {
	const paths = workflow.env.BOOK_PATHS.trimEnd().split("\n");
	expect(workflow.on.push.paths).toEqual(paths.map((p: string) => p.endsWith("/") ? `${p}**` : p));
	expect(workflow.on.pull_request.paths).toEqual(workflow.on.push.paths);
	expect(workflow.on.push.branches).toEqual(["master"]);
	expect(workflow.on).not.toHaveProperty("pull_request_target");
	expect(workflow.permissions).toEqual({ contents: "read" });
	expect(build.permissions).toBeUndefined();
	expect(build.if).toBeUndefined();
	const upload = action(build.steps, "actions/upload-pages-artifact");
	expect(upload.if).toBe(deploy.if);
	for (const rule of [upload.if, deploy.if, build.steps.find((s: any) => s.id === "artifact").if]) {
		expect(canPublish(rule, "rcarmo/tsuri", "refs/heads/master", "push")).toBe(true);
		expect(canPublish(rule, "rcarmo/tsuri", "refs/heads/master", "workflow_dispatch")).toBe(true);
		expect(canPublish(rule, "rcarmo/tsuri", "refs/pull/3/merge", "pull_request")).toBe(false);
		expect(canPublish(rule, "rcarmo/tsuri", "refs/heads/master", "pull_request")).toBe(false);
		expect(canPublish(rule, "someone/tsuri", "refs/heads/master", "push")).toBe(false);
		expect(canPublish(rule, "rcarmo/tsuri", "refs/heads/topic", "workflow_dispatch")).toBe(false);
	}
	expect(deploy.concurrency).toEqual({ group: "tsuri-book-publication", queue: "max", "cancel-in-progress": false });
	expect(deploy.environment.name).toBe("github-pages");
	expect(deploy.permissions).toEqual({ actions: "read", contents: "write", pages: "write", "id-token": "write" });
	expect(action(deploy.steps, "actions/checkout")).toBeUndefined();
	for (const s of [...build.steps, ...deploy.steps]) {
		if (s.uses && !s.uses.startsWith("./")) expect(s.uses).toMatch(/@[a-f0-9]{40}$/);
	}
});

test("freshness checks current master under the publication lock on each job attempt", () => scratch((dir) => {
	const repo = join(dir, "tsuri.git");
	mkdirSync(repo);
	let attempt = 0;
	function git(...args: string[]) {
		const result = execute(["git", ...args], repo);
		if (result.status !== 0) throw new Error(result.stderr);
		return result.stdout.trim();
	}
	function commit(file: string, text: string) {
		writeFileSync(join(repo, file), text);
		git("add", file);
		git("commit", "-qm", `${file}: ${text}`);
		return git("rev-parse", "HEAD");
	}
	function eligible(sha: string) {
		const runner = join(dir, `attempt-${++attempt}`);
		mkdirSync(runner);
		const output = join(runner, "output");
		writeFileSync(output, "");
		const result = execute(["bash", "-c", step("freshness").run], runner, {
			BOOK_PATHS: workflow.env.BOOK_PATHS, RUNNER_TEMP: runner, GITHUB_OUTPUT: output,
			GITHUB_SERVER_URL: `file://${resolve(dir, "..")}`, GITHUB_REPOSITORY: `${dir.split("/").at(-1)}/tsuri`, GITHUB_SHA: sha,
		});
		if (result.status !== 0) throw new Error(result.stderr);
		const value = readFileSync(output, "utf8");
		expect(["", "fresh=true\n"]).toContain(value);
		return !!value;
	}
	git("init", "-q", "-b", "master");
	git("config", "user.name", "Book Test"); git("config", "user.email", "book@example.invalid");
	const old = commit("README.md", "book-v1");
	const unrelated = commit("search.go", "other project work");
	expect(eligible(old)).toBe(true);
	git("checkout", "-qb", "book-branch");
	const unmerged = commit("README.md", "book-v2");
	expect(eligible(unmerged)).toBe(false);
	git("checkout", "-q", "master");
	git("merge", "--no-ff", "-qm", "Merge book", "book-branch");
	const newer = git("rev-parse", "HEAD");
	expect(eligible(newer)).toBe(true);
	expect(eligible(old)).toBe(false); // The earlier build completes after the newer one.
	expect(eligible(unrelated)).toBe(false);
	expect(eligible(newer)).toBe(true); // A retry can reuse the same result.
	const restored = commit("README.md", "book-v1");
	expect(eligible(old)).toBe(false); // Same tree content cannot bypass a newer revision.
	expect(eligible(restored)).toBe(true);
	git("reset", "--hard", unrelated);
	expect(eligible(newer)).toBe(false);
}));

test("retry selects the original immutable Pages tar and rejects changed or expired artifacts", () => scratch((dir) => {
	const pages = action(deploy.steps, "actions/deploy-pages");
	const upload = action(build.steps, "actions/upload-pages-artifact");
	const download = action(deploy.steps, "actions/download-artifact");
	expect(upload.with).toMatchObject({ "include-hidden-files": true, path: "book/site/" });
	expect(build.outputs).toEqual({ artifact_id: "${{ steps.upload.outputs.artifact_id }}", artifact_name: "${{ steps.artifact.outputs.name }}" });
	expect(pages.with.artifact_name).toBe("${{ needs.build.outputs.artifact_name }}");
	expect(download.with["artifact-ids"]).toBe("${{ needs.build.outputs.artifact_id }}");
	for (const publication of [pages, download, action(deploy.steps, "peaceiris/actions-gh-pages")])
		expect(publication.if).toBe("steps.freshness.outputs.fresh == 'true'");
	const cli = join(dir, "gh");
	writeFileSync(cli, '#!/bin/sh\n[ "$4" = "repos/rcarmo/tsuri/actions/runs/42/artifacts" ] && [ "$6" = "name=site-42-1" ] || exit 1\nprintf "%s" "$RESPONSE"\n');
	chmodSync(cli, 0o755);
	const validation = deploy.steps.find((s: any) => s.name === "Verify the artifact selected by deploy-pages").run;
	const entry = { id: 17, name: "site-42-1", expired: false };
	const run = (artifacts: typeof entry[]) => execute(["bash", "-c", validation], dir, {
		PATH: `${dir}:${process.env.PATH}`, GITHUB_RUN_ID: "42", GITHUB_RUN_ATTEMPT: "2", GITHUB_REPOSITORY: "rcarmo/tsuri",
		ARTIFACT_ID: "17", ARTIFACT_NAME: "site-42-1", RESPONSE: JSON.stringify({ total_count: artifacts.length, artifacts }),
	}).status;
	expect(run([entry])).toBe(0);
	expect(run([entry, entry])).not.toBe(0);
	expect(run([{ ...entry, id: 18 }])).not.toBe(0);
	expect(run([{ ...entry, expired: true }])).not.toBe(0);
	expect(run([])).not.toBe(0);
	const site = join(dir, "site");
	mkdirSync(join(site, "book"), { recursive: true }); mkdirSync(join(dir, "book-artifact"));
	for (const file of [".nojekyll", "index.html", "book/tsuri.pdf"]) writeFileSync(join(site, file), file);
	const packed = execute(["tar", "--dereference", "--hard-dereference", "--directory", site, "-cf", join(dir, "book-artifact/artifact.tar"), "--exclude=.git", "--exclude=.github", "."], dir);
	expect(packed.status).toBe(0);
	const unpack = deploy.steps.find((s: any) => s.name === "Unpack the branch mirror").run;
	expect(execute(["bash", "-c", unpack], dir, { RUNNER_TEMP: dir }).status).toBe(0);
	expect(readFileSync(join(dir, "book-mirror/book/tsuri.pdf"), "utf8")).toBe("book/tsuri.pdf");
}));
