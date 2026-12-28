# Release builds

`scripts/build-release.sh` builds everything into `dist/` (see its header). This page covers what a
release build needs beyond a plain local build.

## The macOS 26 layered icon

Twinnel.app carries two icons:

- `AppIcon.icns` (`CFBundleIconFile`), from `assets/appicon/macos/twinnel.icns`. Every build has it;
  macOS 15 and earlier show it.
- `Assets.car` (`CFBundleIconName` = `twinnel`), compiled from the Icon Composer document
  `assets/appicon/twinnel.icon`. macOS 26 shows it in every appearance (Default, Dark, Clear, Tinted).

Compiling the `.icon` needs `actool` from Xcode 26 (`xcrun --find actool`). A Mac with only the
Command Line Tools has no `actool`: the build then prints a warning and the app has the `.icns`
only, which macOS 26 shows on a plain plate in Clear and Tinted mode. Release builds set
`TWINNEL_REQUIRE_LAYERED_ICON=1`, which turns that warning into an error, so a release never ships
without the layered icon by accident.

```sh
TWINNEL_REQUIRE_LAYERED_ICON=1 scripts/build-release.sh -v 1.2.3
```

Check a built app:

```sh
plutil -p dist/app/darwin-arm64/Twinnel.app/Contents/Info.plist | grep CFBundleIcon
xcrun assetutil --info dist/app/darwin-arm64/Twinnel.app/Contents/Resources/Assets.car | head
```

## Release workflow (GitHub Actions)

`.github/workflows/release.yml` runs on a pushed tag `v*` and by hand (Actions → release → Run
workflow, `dry_run` on by default). Three jobs:

| Job | Runner | What it does |
|---|---|---|
| `cli` | ubuntu-latest | `go test ./...`, then `scripts/build-release.sh --no-app` for darwin/arm64, darwin/amd64, linux/amd64, linux/arm64 (pure Go cross-builds); checks that `twinnel version --short` and `twinnel-helper -version` print the tag's version and that `install.sh --dry-run` plans the systemd unit |
| `app` | macos-26 (Xcode 26) | `build-release.sh --targets "" --app-platform darwin/universal` with `TWINNEL_REQUIRE_LAYERED_ICON=1`: one universal Twinnel.app (app, CLI and helper each arm64 + x86_64), ad-hoc signed, as `.dmg` and `.zip`; checks Assets.car, the architectures, the signature and the version |
| `linux-app` | ubuntu-latest | `build-release.sh --targets "" --app-platform linux/amd64,linux/arm64 --appimage`: the Linux app archives, AppImages and the PKGBUILD (`scripts/package-linux-app.sh`, files in `packaging/linux`); checks the architectures and the version, runs `install.sh --no-helper` / `uninstall.sh` in a scratch home, unpacks the amd64 AppImage, and builds the Arch package with `makepkg` in an `archlinux:base-devel` container |
| `release` | ubuntu-latest | merges the assets, writes `SHA256SUMS`, writes release notes from the commits since the previous `v*` tag, and creates a **draft** release (`--prerelease` for tags with a `-`, like `v0.2.0-rc1`). A rerun on the same tag replaces the draft's assets |

Versions are dates: `YY.MDD.N`, the N-th release of that day (from 26.1228.1; before it, 0.1.x).
28 December 2026 is `v26.1228.1`; 5 January 2027 is `v27.105.1`, without a leading zero in any part
(SemVer and Windows' file version want plain numbers), which still sorts by date. A pre-release adds
`-rc1`. Never go back to a smaller scheme: installed copies would take it for an older version.

Version: the tag without the `v` (`v0.1.0` → `0.1.0`), stamped with `-ldflags -X` into
`core/version.Version` (CLI, app) and `core/engine.HelperVersion` (helper); `CFBundleShortVersionString`
is its numeric part. A dry run from a branch uses `git describe` (`0.0.0-<n>-g<hash>` before the
first tag).

Assets of `v0.1.0`:

```
Twinnel_0.1.0_macos_universal.dmg
Twinnel_0.1.0_macos_universal.zip
twinnel_0.1.0_darwin_arm64.tar.gz   twinnel, twinnel-helper, README.md, LICENSE, INSTALL.md
twinnel_0.1.0_darwin_amd64.tar.gz
twinnel_0.1.0_linux_amd64.tar.gz    the same, plus install.sh and twinnel-helper.service
twinnel_0.1.0_linux_arm64.tar.gz
Twinnel_0.1.0_linux_amd64_app.tar.gz   the Linux app: Twinnel, bin/twinnel, bin/twinnel-helper,
Twinnel_0.1.0_linux_arm64_app.tar.gz   desktop entry, icons, install.sh, uninstall.sh
Twinnel_0.1.0_linux_amd64.AppImage     the same app in one file
Twinnel_0.1.0_linux_arm64.AppImage
PKGBUILD                               Arch Linux (twinnel-bin) of the _app archives, with
twinnel-bin.install                    their SHA-256; its install hooks
SHA256SUMS
```

Signing stays ad hoc (no Developer ID, no notarization); `docs/install.md` tells users how to
open the app. The macOS job is the only one billed at 10x, so it builds just the app; Go
modules and the build cache are cached by `actions/setup-go`.

The Linux app archives are named `_app` so that they do not collide with the CLI archives on a
case-insensitive file system. The AppImage runtime (AppImage/type2-runtime) is pinned by tag and
SHA-256 in `scripts/package-linux-app.sh`; to move to a newer one, change both there.

`packaging/linux/twinnel-helper.service` is a reference copy of the unit `twinnel helper install`
writes; `platform/linux/packaging_test.go` fails when they differ
(`TWINNEL_UPDATE_GOLDEN=1 go test ./platform/linux` rewrites it).

## Updates of the app itself

关于 → 检查更新 → 更新并重启 replaces the app with the latest release, starts it again and then
updates the helper (one administrator prompt; `cmd/app/selfupdate.go`). MyGo's updater reads
`update-<os>-<arch>.json` of the latest release, downloads `Twinnel_<v>_update_<os>-<arch>.tar.gz`
and installs it only when its Ed25519 signature matches the public key in the running app.

- `packaging/update.pub` is the public key, built into every app. Without that file, builds have no
  updates and 检查更新 links to the release page.
- The private key is the repository secret `TWINNEL_UPDATE_PRIVATE_KEY`; only the `release` job of a
  tag reads it. **Keep a copy offline.** If it is lost, installed apps accept no more updates and each
  must be updated by hand once, to a build with a new key. If it leaks, replace both the same way.
- `scripts/updatepack` makes the archives (`pack`, from `build-release.sh`) and the signed manifests
  (`sign`). Its test installs one with the real updater.
- Copies in a place the user cannot write (pacman, `--system`) and AppImages keep the download link.

To cut a release:

```sh
v=$(date +%y.%-m%d).1   # .2 for the day's second release
git tag -a "v$v" -m "Twinnel $v"
git push origin "v$v"
# wait for the run, then review and publish the draft on the Releases page
```
