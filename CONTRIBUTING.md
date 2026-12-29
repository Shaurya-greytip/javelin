# Contributing to Javelin

Javelin is a Java-focused fork of [px0](https://github.com/px0-ai/px0). Bug reports, ideas and pull requests are welcome.

## Where to report a problem

- **Java navigation, project tabs, running apps, services or the Mac app:** open an issue on [this repository](https://github.com/Shauryapst/javelin/issues). These parts exist only here.
- **Anything else:** if it also happens in the official px0, report it [there](https://github.com/px0-ai/px0/issues), so that everyone gets the fix.

Please include your operating system, the version (`javelin -version`), the steps to reproduce it, and what you expected. For a Java problem, add the build tool and the message shown when you click **LSP** in the status bar.

## Make a change

1. Branch from `javelin`.
2. Read [AGENT.md](AGENT.md). It covers the code layout and the rules for people and coding agents alike.
3. Make the change, with a test for it.
4. Run `make test`. For a Java change, also try a project whose build is broken, since navigation has to keep working there.
5. Update the docs that describe what you changed. [This table](docs/agents/README.md#documentation-mapping-matrix) says which.

The Go module, the browser storage keys and some internal names are still `px0`. Leave them: nobody sees them, and px0's updates are easier to merge that way.
