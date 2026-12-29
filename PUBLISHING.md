# Building and Releasing Javelin

Javelin has no published releases yet. This guide covers building it for yourself, and what to do if you want to publish one.

## What you need

- Go 1.25 or newer, and Node.js 18 or newer
- For the Mac app: a Mac with Apple's command line tools (`xcode-select --install`)

## Check it first

```bash
make test
make build
./px0 -version
```

`make build` also replaces any `px0` already on your `PATH` with the new one.

## Mac app

```bash
make app
```

This creates `dist/Javelin.app`. If a built Twig is at `../twig/twig`, it is included for the **Git** view.

The app is signed for local use only and is not notarized, so macOS blocks a copy downloaded onto another Mac. Sharing it needs an Apple Developer account, or building it on that Mac.

> [!NOTE]
> `make dist`, `make publish` and `make clean` delete the `dist` folder, including the app. Move the app to Applications if you want to keep it, or run `make app` last.

## Command-line builds for other systems

```bash
make dist
```

This builds `px0` for Linux, macOS, Windows and the BSDs into `dist/`.

## Publish a release

1. Choose the version, without a leading `v`, and run:

   ```bash
   make publish 0.2.0
   ```

   It updates `VERSION`, builds `dist/`, commits, and tags `v0.2.0`.

2. Push the branch and that tag to the fork, not to px0. Replace `fork` with the name of your remote:

   ```bash
   git push fork javelin v0.2.0
   ```

   If GitHub Actions is enabled on the fork, the tag starts [the release workflow](.github/workflows/release.yml). It attaches the command-line builds and `checksums.txt` to a GitHub release. It does not build the Mac app.

The message at the end of `make publish` still shows px0's own push command, which targets `origin master`. Use the one above.

## Updates

`px0 --update` and `install.sh` download from `px0-ai/px0`, so both replace Javelin with the official px0. That is why updating on startup is off here (`-no-update` defaults to `true`). After Javelin has releases of its own, set `PX0_REPO=Shauryapst/javelin` to make the updater use them, or change `defaultRepo` in [`internal/update/update.go`](internal/update/update.go).

## Bring in changes from px0

```bash
git fetch origin
git merge origin/master
```

This assumes `origin` is `px0-ai/px0`. Expect conflicts in the docs and page text, where the product name differs. Run `make test` afterwards.
