import {expect, test} from 'bun:test';
import {resolve} from 'node:path';
const root=resolve(import.meta.dir,'..');

test('differential gate selects canonical named matching and reviewed browser tests', async()=>{
 const makefile=await Bun.file(resolve(root,'Makefile')).text();
 const native=['TestQueryRankingOracle','TestFieldMatchingAnalysedLanguages','TestFieldMatchingPhrases','TestFieldMatchingIsolatedFields','TestSelectionSorts','TestObjectIndependentCodecGoldens'];
 const browser=['TestMultiEngineSearch','TestMultiEngineFieldSearch','TestMultiEngineReviewed'];
 for(const name of [...native,...browser])expect(makefile).toContain(name);
 expect(makefile).not.toContain('TestFieldMatchingFieldsAndPhrases');
 expect(makefile).toContain('tools/gate-execution.ts');
});

test('CGO-free cross-build disables inherited race instrumentation',async()=>{
 const source=await Bun.file(resolve(root,'tools/cross-build.sh')).text();
 expect(source).toContain('build -race=false');
});
