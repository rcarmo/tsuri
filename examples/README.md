# Examples

`site/` contains tiny original MIT-licensed input pages for the CLI. Run `tsuri update --state ./tsuri-state --out ./public-search --site examples/site --complete`, then serve and query as shown in [cmd/tsuri](../cmd/tsuri/README.md). The CLI publishes the embedded browser client with the generation.

`embed/` is the generic Go consumer example. It uses the supported public library API and receipt contract without an application-specific dependency.
