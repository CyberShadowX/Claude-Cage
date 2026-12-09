# CyberShadowX/Claude-Cage fork

This fork tracks [Lee-xeo/Claude-Cage](https://github.com/Lee-xeo/Claude-Cage) and carries a few fixes on top of it. Everything in this directory belongs to the fork; upstream files are not changed beyond the commits in `patches.txt`.

## Fixes

| Commit | Fix |
| --- | --- |
| `41ac8463` | Enable the bundled core's IPv6 when the selected route has a hostname server, so IPv6-only relays (AAAA only) connect. |
| `f089e17b` | REALITY nodes offer the X25519MLKEM768 key share by default, like Xray clients; servers that require it otherwise fail with `REALITY authentication failed`. |
| `a088d113` | After an in-app update has been downloaded, a patched backend restores the signed original so the signed installer accepts the installation. |
| `fcbc9d8b` | While the patched backend is installed, the terminal `cage update` explains to update from the Cage window (the signed installer rejects a CLI caller whose image was moved). |
| `0942ac5c` | Upstream backport (#1390): device reset and hostname changes work on moved storage (CageData). Already in upstream releases after v0.2.5. |

## Branches

- `main`: upstream `main` merged in regularly, plus the fixes. The fixes keep their commit SHAs because upstream is merged, not rebased.
- `vX.Y.Z-patched`: the upstream release tag with `patches.txt` applied. The patcher builds the local backend from it.
- `2612xx-CyberShadowX-*`: one fix each, for upstream pull requests.

## How it stays up to date

`patcher/cage-patcher.ps1` runs from Task Scheduler (`patcher/install.ps1`) at logon and every 30 minutes:

1. Merges upstream `main` into this fork's `main` and pushes it. On a conflict nothing is pushed and a Windows notification appears.
2. Reads the installed Cage version, applies `patches.txt` on top of that upstream tag, runs the patched packages' tests and builds `resources\cage.exe` (`patcher/build-cage-backend.sh`). Patches already in the tag are skipped. The result is pushed as `vX.Y.Z-patched`.
3. If the installed backend is the signed original, keeps a copy of it and installs the patched build. It records both in `%USERPROFILE%\.claude-cage\patched-backend.json`.

When you click **Update** in the Cage window, the patched backend restores the signed original as soon as the update is downloaded (commit `a088d113`). The official installer then installs the new version, and the next patcher run builds and installs the patched backend for it. If Cage started less than 20 minutes earlier (it restarts after an update), the patcher stops it through the running backend, switches the file and starts it again; otherwise it switches the file the next time Cage is closed and shows one notification. Use the window, not `cage update`, to update while patched.

Log: `F:\AI\AIProjects\Claude Code\logs\cage-patcher.log`. Builds: `F:\AI\Tools\cage-patcher\builds`.

## Adding or retiring a fix

Commit the fix on `main` and add its full SHA to `patches.txt`. When upstream ships the same fix, the patcher skips it automatically; remove the line once no installed version needs it.

To go back to the plain official backend: run `patcher/install.ps1 -Uninstall`, quit Cage, copy `cage.official.exe` from the newest build directory over `D:\Install_Free\Cage\resources\cage.exe`, and delete `patched-backend.json`.
