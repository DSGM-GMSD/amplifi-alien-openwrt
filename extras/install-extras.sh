#!/bin/sh
# Reinstall the alien-screen daemon and its dependencies after sysupgrade.
# Run from a machine with ssh access to the router:
#   sh extras/install-extras.sh [root@192.168.1.1]
# The base image must provide the USB CDC-ACM driver (/dev/ttyACM0).
set -eu

ROUTER="${1:-root@192.168.1.1}"
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)

for f in alien-screen.lua alien-screen.init alien-stty; do
	if [ ! -f "$HERE/$f" ]; then
		echo "missing $HERE/$f" >&2
		exit 1
	fi
done

echo "Uploading alien-screen extras to $ROUTER..."
tar -cf - -C "$HERE" alien-screen.lua alien-screen.init alien-stty | ssh "$ROUTER" '
set -eu
tmp=$(mktemp -d)
trap "rm -rf $tmp" EXIT
tar -xf - -C "$tmp"

if command -v apk >/dev/null 2>&1; then
	apk update >/dev/null
	apk add lua >/dev/null
elif command -v opkg >/dev/null 2>&1; then
	opkg update >/dev/null
	opkg install lua >/dev/null
else
	echo "no apk or opkg found" >&2
	exit 1
fi

cp "$tmp/alien-screen.lua" /usr/sbin/alien-screen
cp "$tmp/alien-screen.init" /etc/init.d/alien-screen
cp "$tmp/alien-stty" /usr/sbin/alien-stty
chmod 755 /usr/sbin/alien-screen /etc/init.d/alien-screen /usr/sbin/alien-stty

/etc/init.d/alien-screen enable
/etc/init.d/alien-screen restart
sleep 2
if ubus call service list "{\"name\":\"alien-screen\"}" | grep -q "\"running\": true"; then
	echo "alien-screen is running"
else
	echo "alien-screen is NOT running" >&2
	exit 1
fi
'
