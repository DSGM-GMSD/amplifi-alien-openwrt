# Bundled iperf3

The Go installer embeds `iperf3` for the stock 4.0.8 root step. The user does
not need to install it separately when the binary for their platform is in
this directory. The embedded copy is extracted to a temporary directory at
run time and removed when the installer exits.

Any packaged build MUST include `iperf3` for its target platform.

## Included platforms

All builds are `iperf3` 3.22.x with the BSD 3-Clause license (`LICENSE-iperf3`).
OpenSSL authentication and SCTP are disabled in the Linux builds.

| Platform | File | Origin | SHA-256 |
|---|---|---|---|
| `windows-amd64` | `iperf3.exe`, `cygwin1.dll` | `iperf-3.22.2-win64.zip` from <https://github.com/ar51an/iperf3-win-builds/releases/tag/3.22.2> (iperf 3.22.2) | `iperf3.exe`: `6126a56429e977648c621f70bc053b338365b438ff52a16bc09aa07996fe804d`; `cygwin1.dll`: `ed9d5379061e5de79c3375cc62246c2142ea1c97d94f4d16bfbea6fb1b7fc889` |
| `linux-amd64` | `iperf3` | Static build from <https://github.com/esnet/iperf/archive/refs/tags/3.22.tar.gz> in Alpine 3.20 (`./configure --without-openssl --without-sctp --disable-shared CFLAGS=-O2`, `make LDFLAGS=-all-static`, `strip`) | `4f205f7f754039a4511aa87b9887c0ff61b058c1010f4ec15ad9e6bd62150c92` |
| `linux-arm64` | `iperf3` | Same source and commands, `--platform linux/arm64` | `53b210e2373cb88077793590a256e417501a5c49b59b2bc4b19df83cb9b1d79c` |

The Windows build uses the Cygwin runtime (`cygwin1.dll`). Cygwin is free
software under GPLv3 or later with a linking exception; see
<https://cygwin.com/licensing.html>. The DLL is redistributed unmodified next
to `iperf3.exe`, as the build requires.

The Windows `iperf3.exe` is not digitally signed. Windows can show a security
or firewall window the first time it runs. The installer tells the user to
choose Allow (or More info, then Run anyway).

## macOS

No `darwin-amd64` or `darwin-arm64` binary is included yet. A macOS packaged
build MUST add `tools/iperf3/darwin-<arch>/iperf3` before building, or the
installer reports `iperf3` missing and asks for it on `PATH`.

## Updating

Put the new files in `tools/iperf3/<goos>-<goarch>/`, update the table above,
run `go build` in `installer/`, and test the root step or the bundled
`iperf3 --version` output.
