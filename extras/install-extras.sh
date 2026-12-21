#!/bin/sh
# Install the alien-screen, alien-stty and alien-fan packages on the router.
# Run from a machine with ssh access and Internet:
#   sh extras/install-extras.sh [root@192.168.1.1]
# Set ALIEN_EXTRAS_RELEASE to use another release tag, or ALIEN_EXTRAS_URL to
# use another download base URL. The router needs apk (OpenWrt snapshots).
set -eu

ROUTER="${1:-root@192.168.1.1}"
TAG="${ALIEN_EXTRAS_RELEASE:-extras-2026.12.21-r2}"
URL_BASE="${ALIEN_EXTRAS_URL:-https://github.com/DSGM-GMSD/amplifi-alien-openwrt/releases/download/$TAG}"
CACHE="${TMPDIR:-/tmp}/amplifi-alien-extras-$TAG"
APKS="alien-stty-2026.12.21-r2.apk alien-screen-2026.12.21-r2.apk alien-fan-2026.12.21-r2.apk amplifi-alien-extras-2026.12.21-r2.apk"

fetch() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL -o "$CACHE/$1" "$URL_BASE/$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$CACHE/$1" "$URL_BASE/$1"
	else
		echo "need curl or wget to download the release assets" >&2
		exit 1
	fi
}

mkdir -p "$CACHE"
for f in $APKS sha256sums; do
	if [ ! -f "$CACHE/$f" ]; then
		echo "Downloading $f..."
		fetch "$f"
	fi
done

if command -v sha256sum >/dev/null 2>&1; then
	(cd "$CACHE" && sha256sum -c sha256sums)
elif command -v shasum >/dev/null 2>&1; then
	(cd "$CACHE" && shasum -a 256 -c sha256sums)
else
	echo "need sha256sum or shasum to verify the packages" >&2
	exit 1
fi

echo "Installing extras on $ROUTER..."
tar -cf - -C "$CACHE" $APKS | ssh "$ROUTER" '
set -eu
tmp=$(mktemp -d)
trap "rm -rf $tmp" EXIT
tar -xf - -C "$tmp"

if ! command -v apk >/dev/null 2>&1; then
	echo "apk not found; these packages need an OpenWrt snapshot with apk" >&2
	exit 1
fi

apk update >/dev/null 2>&1 || true
apk add --allow-untrusted --force-overwrite "$tmp"/*.apk

/etc/init.d/alien-screen enable
/etc/init.d/alien-screen restart
/etc/init.d/alien-fan enable
/etc/init.d/alien-fan start || true
sleep 2
if ubus call service list "{\"name\":\"alien-screen\"}" | grep -q "\"running\": true"; then
	echo "alien-screen is running"
else
	echo "alien-screen is NOT running" >&2
	exit 1
fi
'
