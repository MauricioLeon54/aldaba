# Preparing a box

**Status:** the scripts were run on OpenWrt in a container. The whole procedure has not been done on a real box.

> [!CAUTION]
> A new GL.iNet box is a router: it hands out addresses and routes traffic. **Never connect one to a customer's
> network before preparing it.** Preparing it closes its web page and, by default, its SSH access.

## Before you start

- The cloud side of the stage is deployed: [cloud.md](cloud.md).
- The box's serial is registered on your server. It is the address of the internet (WAN) port, printed on the
  label, in lowercase and without colons.
- Your program is built for the box:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath \
  -ldflags "-s -w -X github.com/MauricioLeon54/aldaba/internal/version.Agent=0.1.0" -o acme-box .
```

## What goes on the box

`acme-box` is your profile's id followed by `-box`.

| File | Content | Mode |
| --- | --- | --- |
| `/usr/bin/acme-box` | Your program | 755 |
| `/etc/init.d/acme-box` | `deploy/openwrt/box.init`, with `__SERVICE__` replaced by `acme-box` | 755 |
| `/etc/acme-box/box.env` | `ALDABA_STAGE=dev` and `ALDABA_MQTT_URL=mqtts://<your endpoint>:8883` | 600 |
| `/etc/acme-box/AmazonRootCA1.pem` | [Amazon's root certificate](https://www.amazontrust.com/repository/AmazonRootCA1.pem) | 600 |
| `/etc/acme-box/claim.pem.crt`, `claim.pem.key` | The registration certificate made by `create-claim.sh` | 600 |
| `/etc/acme-box/release.pub.pem` | The public half of your release signing key | 600 |

Your endpoint is the answer of `aws iot describe-endpoint --endpoint-type iot:Data-ATS`.

## Last step: lock it down

Copy the files first, and run this last:

```sh
/etc/init.d/acme-box enable
ALDABA_LAN_IP=192.168.8.1 sh box-network.sh
/etc/init.d/acme-box start
```

It removes the address server, all routing between the two ports, the maker's remote access and password login,
and turns SSH off. Add `ALDABA_BENCH=1` on a desk box to keep SSH with a key.

The address is only a first one. The real one comes from your server, in the `lan` part of the
[configuration](contract.md#5-configuration).

## On site

1. **WAN** port to the internet.
2. **LAN** port to the network where the printers are, if it is a different one.
3. Power. Then read the light:

| Light | Meaning | Do |
| --- | --- | --- |
| Solid | Everything answers | Done |
| Slow blink | Connected, but a device does not answer or the box has no site yet | Check the LAN cable and the device |
| Fast blink | No connection | Check the WAN cable |

**A site with a single network**, which is common in small shops, needs only the WAN cable. The box reaches the
printers through it. Leave the LAN port empty and `lan` out of the configuration.
