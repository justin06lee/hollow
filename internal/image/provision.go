package image

// The Linux desk, described to cloud-init as a shell script.
//
// It runs once, on the golden image's only boot, and turns a stock Alpine
// cloud image into a desk: a virtual display, a window manager, a browser,
// the tools the agent shells out to, one unprivileged user to be the bot, and
// a service that fetches the agent from the host at every boot. The result
// is powered off and every desk is a copy-on-write clone of it.
//
// linuxRecipe numbers this script. Bump it whenever the script changes what a
// desk has, so that hosts with an image built from an older one can say so.
// What the script says while it runs is not that: the lines it writes to the
// console as "hollow: …" are read by the host as progress (provisionPercent).
//
// Alpine, because it is the smallest thing that has a package for everything
// here. Idle, the whole desk is well under a hundred megabytes; the browser
// is what costs memory, and the browser would cost the same anywhere.
const linuxRecipe = 3

const linuxProvision = `#!/bin/sh
cat > /root/hollow-provision.sh <<'BODY'
set -eu
set -o pipefail
# Each step is said on the console too, where the host reads how far this is.
say() {
	echo "hollow: $*"
	if [ -n "${CON:-}" ]; then echo "hollow: $*" > "$CON" 2>/dev/null || true; fi
}
say "provisioning alpine $(cat /etc/alpine-release)"

# A guest with no clock device (Apple's Virtualization framework has none)
# starts in 1970, and every TLS certificate looks invalid; set it first.
say "setting the clock"
timeout 20 ntpd -nqp pool.ntp.org >/dev/null 2>&1 || timeout 20 ntpd -nqp time.apple.com >/dev/null 2>&1 || true

if ! grep -q '^[^#].*/community' /etc/apk/repositories; then
	v=$(cut -d. -f1,2 /etc/alpine-release)
	echo "https://dl-cdn.alpinelinux.org/alpine/v$v/community" >> /etc/apk/repositories
fi
say "installing packages"
apk update
# apk names each package as "(12/345) Installing …": most of the build's
# time is here, so that count is passed on.
apk add --no-cache xvfb xdotool openbox xterm ffmpeg chromium \
	font-dejavu font-noto font-noto-emoji font-noto-cjk dbus doas sudo curl \
	xsetroot xrandr xset xdpyinfo xclip mesa-dri-gallium \
	bash coreutils findutils grep sed git python3 jq file unzip 2>&1 |
	while IFS= read -r line; do
		echo "$line"
		case "$line" in
		"("*"/"*") Installing "*)
			n=${line%%)*}; n=${n#(}; n=${n##* }
			say "installing packages (${n%%/*} of ${n##*/})" ;;
		esac
	done

# Chromium's own flags, for however it is started: no first-run questions,
# and no keyring prompt that no one is there to answer.
mkdir -p /etc/chromium
cat > /etc/chromium/chromium.conf <<'CHROMIUM'
CHROMIUM_FLAGS="--no-first-run --no-default-browser-check --password-store=basic --hide-crash-restore-bubble"
CHROMIUM

say "creating the bot user"
if ! id bot >/dev/null 2>&1; then
	adduser -D -s /bin/sh bot
fi
echo "bot ALL=(ALL) NOPASSWD: ALL" > /etc/sudoers.d/bot
chmod 440 /etc/sudoers.d/bot
mkdir -p /etc/doas.d
echo "permit nopass bot" > /etc/doas.d/bot.conf

say "installing the session"
cat > /usr/local/bin/hollow-session <<'SESSION'
#!/bin/sh
# hollow-session: bring up the display, fetch the agent from the host, run it.
set -u
if [ -f /etc/hollow/desk.env ]; then . /etc/hollow/desk.env; fi
: "${HOLLOW_HOST:=10.0.2.2}"
: "${HOLLOW_PORT:=7070}"
: "${HOLLOW_WIDTH:=1280}"
: "${HOLLOW_HEIGHT:=800}"
export DISPLAY=:0
export HOME=/home/bot
export XDG_RUNTIME_DIR=/tmp/xdg-bot
mkdir -p "$HOME/bin" "$XDG_RUNTIME_DIR"
chmod 700 "$XDG_RUNTIME_DIR"
cd "$HOME"

Xvfb :0 -screen 0 "${HOLLOW_WIDTH}x${HOLLOW_HEIGHT}x24" -ac -nolisten tcp -noreset >/tmp/xvfb.log 2>&1 &
i=0
while ! xdpyinfo >/dev/null 2>&1; do
	i=$((i+1)); [ "$i" -gt 100 ] && break
	sleep 0.1
done
xsetroot -solid '#1b1e2b' || true
openbox >/tmp/openbox.log 2>&1 &

if [ -f /etc/hollow/hollow-agent ]; then
	# a host the guest can't reach on its loopback put the agent on the ISO
	cp /etc/hollow/hollow-agent "$HOME/bin/hollow-agent.tmp"
else
	url="http://$HOLLOW_HOST:$HOLLOW_PORT/v1/agent/hollow-agent"
	while ! curl -fsS --max-time 30 "$url" -o "$HOME/bin/hollow-agent.tmp"; do
		echo "waiting for $url"
		sleep 1
	done
fi
mv "$HOME/bin/hollow-agent.tmp" "$HOME/bin/hollow-agent"
chmod 755 "$HOME/bin/hollow-agent"
exec "$HOME/bin/hollow-agent" -listen 0.0.0.0:7000 -display :0
SESSION
chmod 755 /usr/local/bin/hollow-session

cat > /etc/init.d/hollow <<'SERVICE'
#!/sbin/openrc-run
description="hollow desk: display, window manager, and the agent"
command="/usr/local/bin/hollow-session"
command_user="bot:bot"
command_background="yes"
pidfile="/run/hollow-session.pid"
output_log="/var/log/hollow-session.log"
error_log="/var/log/hollow-session.log"

depend() {
	need localmount
	after bootmisc networking dbus
}

start_pre() {
	mkdir -p /mnt/hollow /etc/hollow /tmp/.X11-unix
	chmod 1777 /tmp/.X11-unix
	for dev in /dev/sr0 /dev/sr1 /dev/vdb /dev/vdc; do
		[ -e "$dev" ] || continue
		if mount -t iso9660 -o ro "$dev" /mnt/hollow 2>/dev/null; then
			if [ -f /mnt/hollow/hollow.env ]; then
				cp /mnt/hollow/hollow.env /etc/hollow/desk.env
				chmod 644 /etc/hollow/desk.env
				rm -f /etc/hollow/hollow-agent
				if [ -f /mnt/hollow/hollow-agent ]; then
					cp /mnt/hollow/hollow-agent /etc/hollow/hollow-agent
					chmod 755 /etc/hollow/hollow-agent
				fi
				umount /mnt/hollow
				break
			fi
			umount /mnt/hollow
		fi
	done
	# no clock device under Apple's Virtualization framework: the time,
	# before anything checks a certificate
	timeout 10 ntpd -nqp pool.ntp.org >/dev/null 2>&1 || true
	touch /var/log/hollow-session.log
	chown bot:bot /var/log/hollow-session.log

	# Compressed swap in RAM, as big as RAM. A browser's working set
	# compresses three or four to one, so a small desk behaves like one twice
	# its size instead of thrashing when a heavy page loads.
	if modprobe zram 2>/dev/null && [ -e /sys/block/zram0 ] && ! grep -q zram0 /proc/swaps; then
		for alg in zstd lz4 lzo-rle lzo; do
			grep -qw "$alg" /sys/block/zram0/comp_algorithm && { echo "$alg" > /sys/block/zram0/comp_algorithm; break; }
		done
		awk '/MemTotal/ {print $2 * 1024}' /proc/meminfo > /sys/block/zram0/disksize
		mkswap /dev/zram0 >/dev/null && swapon -p 100 /dev/zram0
		sysctl -qw vm.swappiness=100 vm.page-cluster=0 2>/dev/null
	fi
	# Hands memory the guest frees back to the host.
	modprobe virtio_balloon 2>/dev/null
	return 0
}
SERVICE
chmod 755 /etc/init.d/hollow
# what rc-update does, by hand when it won't (Alpine's aarch64 cloud image
# says "Data consistency error")
rc-update add hollow default || ln -sf /etc/init.d/hollow /etc/runlevels/default/hollow
rc-update add dbus default || ln -sf /etc/init.d/dbus /etc/runlevels/default/dbus || true
[ -e /etc/runlevels/default/hollow ]

say "retiring cloud-init"
mkdir -p /etc/cloud
touch /etc/cloud/cloud-init.disabled
say "done"
BODY

# the host reads the console: a serial port under QEMU, a virtio console
# under Apple's Virtualization framework
CON=/dev/ttyS0
[ -c /dev/hvc0 ] && CON=/dev/hvc0
if CON=$CON sh /root/hollow-provision.sh > /root/hollow-provision.log 2>&1; then
	echo "HOLLOW-PROVISION-OK" > $CON
else
	echo "HOLLOW-PROVISION-FAILED (see /root/hollow-provision.log)" > $CON
	tail -n 40 /root/hollow-provision.log > $CON
fi
sleep 1
poweroff
`

const linuxMetaData = "instance-id: hollow-golden\nlocal-hostname: hollow\n"
