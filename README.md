<h1><img src="web/icon.svg" alt="" width="40" align="top"> Javelin</h1>

A small desktop app for working on several Java projects in one window. Java navigation works like IntelliJ's, even when the build is broken.

- **Navigate:** definitions, implementations, super methods, callers and type hierarchies.
- **Run:** start and stop Spring Boot apps, Homebrew services and Docker containers, and read their logs.
- **Review:** Git changes and pull requests, next to the code.
- **Edit with an agent:** select code and hand the change to Claude, Grok Build or Gemini.

Javelin is made by [Shauryapst](https://github.com/Shauryapst). It is built on [px0](https://github.com/px0-ai/px0) by Arpit Bhayani.

## Install

You need Go 1.25 or newer, Node.js, and Apple's command line tools (`xcode-select --install`).

```bash
brew install go node jdtls
git clone -b javelin https://github.com/Shauryapst/javelin.git
cd javelin
make app
```

This creates `dist/Javelin.app`. Move it to Applications if you like.

On Linux or Windows, or to use a browser instead, run `make build` and then `./javelin`.

To update, run `git pull` and build again.

If you used an earlier version, your settings and projects are copied from `~/.px0` to `~/.javelin` the first time you open Javelin. You can delete `~/.px0` after that.

## Use

Click **Open…** and choose a project folder. **Add projects…** lists every Maven, Gradle and sbt project in a folder at once. To run a project with your own command, such as `./cougar.sh start`, click **⚙** in its row.

| Go to | Shortcut |
| :--- | :--- |
| Definition | `Cmd+Click` or `F12` |
| Implementation | `Cmd+Alt+B` |
| Super method | `Cmd+U` |
| Type hierarchy | `Ctrl+H` |
| References | `Shift+F12` |
| Class | `Cmd+O` |

To edit with an agent, click **Agent** in the status bar of a project and set one up. Then select code and click **Edit Inline**.

On Linux and Windows, use `Ctrl` instead of `Cmd`. Press `?` in a project to see every shortcut.

## More

- [Feature guide](docs/features/README.md)
- [Project tabs, apps and services](docs/features/workbench.md)
- [How Java navigation works](docs/features/lsp-code-intelligence.md#java)
- [Command-line flags](docs/features/remote-workspaces.md#cli-flag-reference)
- [Contributing](CONTRIBUTING.md) and [building a release](PUBLISHING.md)

[MIT](LICENSE). Javelin © Shauryapst, px0 © Arpit Bhayani.
