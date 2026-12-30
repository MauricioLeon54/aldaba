#!/bin/sh
# Turns a GL.iNet GL-MT2500 (OpenWrt) from a home router into an on-site box.
#
# Port roles:
#   WAN (eth0) -> the uplink with internet. The ONLY default route.
#   LAN (eth1) -> the customer's network, where the devices are. We must not route it anywhere.
#
# What this removes from the factory setup, and why:
#   - DHCP server on LAN: would hand out addresses on the customer's network (a rogue DHCP server).
#   - LAN -> WAN forwarding: would open a second way between the customer's network and the internet.
#   - Vendor remote access (GoodCloud, rtty): a third party with a shell on the box.
#   - Password SSH: key-only.
#   - GL.iNet's LED daemon: the agent owns the status light.
#
# Idempotent: safe to run again. A product's image runs it from /etc/uci-defaults on first
# boot with ALDABA_FIRST_BOOT=1.
#
# Usage:
#   ALDABA_LAN_IP=192.168.1.50 ALDABA_LAN_NETMASK=255.255.255.0 sh box-network.sh
#   ALDABA_BENCH=1 ...  keeps key-only SSH and the admin UI reachable on LAN, for the desk kit.
#                          A field box never sets it: nothing listens on the customer's network.
set -eu

: "${ALDABA_LAN_IP:?set ALDABA_LAN_IP to the box's static address on the customer's network}"
ALDABA_LAN_NETMASK="${ALDABA_LAN_NETMASK:-255.255.255.0}"
ALDABA_BENCH="${ALDABA_BENCH:-0}"

# LAN: static address on the customer's network, never a gateway, never a DHCP server.
uci set network.lan.proto='static'
uci set network.lan.ipaddr="$ALDABA_LAN_IP"
uci set network.lan.netmask="$ALDABA_LAN_NETMASK"
uci -q delete network.lan.gateway || true
uci -q delete network.lan.dns || true
uci set dhcp.lan.ignore='1'
uci set dhcp.lan.dhcpv4='disabled'
uci set dhcp.lan.dhcpv6='disabled'
uci set dhcp.lan.ra='disabled'

# Firewall: remove every forwarding rule, so nothing is ever routed between the two segments.
while uci -q get firewall.@forwarding[0] >/dev/null; do
  uci delete firewall.@forwarding[0]
done
uci set firewall.@zone[0].forward='REJECT'
uci set firewall.@zone[1].forward='REJECT'
uci set firewall.@zone[1].input='DROP'

# SSH: key-only. Bound to LAN only on the bench kit; off entirely in the field (IoT Jobs is remote admin).
uci set dropbear.@dropbear[0].PasswordAuth='off'
uci set dropbear.@dropbear[0].RootPasswordAuth='off'
if [ "$ALDABA_BENCH" = '1' ]; then
  uci set dropbear.@dropbear[0].Interface='lan'
  uci set firewall.@zone[0].input='ACCEPT'
else
  uci set dropbear.@dropbear[0].enable='0'
  uci set firewall.@zone[0].input='REJECT'
fi

uci commit network
uci commit dhcp
uci commit firewall
uci commit dropbear

# gl_led is GL.iNet's LED daemon: left running it overrides the status light the agent drives
#. Each name is skipped when this firmware does not ship it.
for service in gl-cloud rtty tailscale zerotier adguardhome gl_led; do
  if [ -x "/etc/init.d/$service" ]; then
    "/etc/init.d/$service" disable 2>/dev/null || true
    "/etc/init.d/$service" stop 2>/dev/null || true
  fi
done
if [ "$ALDABA_BENCH" != '1' ]; then
  for service in nginx uhttpd; do
    if [ -x "/etc/init.d/$service" ]; then
      "/etc/init.d/$service" disable 2>/dev/null || true
    fi
  done
fi

# As the image's /etc/uci-defaults script (ALDABA_FIRST_BOOT=1) nothing has started yet: every
# service reads the committed config when it does. Reloading here would fail (netifd is not up), the
# script would exit non-zero, stay in uci-defaults and reapply the placeholder LAN on every boot.
[ "${ALDABA_FIRST_BOOT:-0}" = '1' ] && exit 0

# reload rather than reboot so a bench operator keeps the session; field images reboot anyway.
/etc/init.d/dnsmasq restart
/etc/init.d/firewall restart
/etc/init.d/network reload
/etc/init.d/dropbear restart

exit 0
