# Preparing a box

**Status:** both ways were tested on 2026-12-30 with real OpenWrt systems in containers and real AWS, including the
exact system inside the firmware image. Neither has been done on a real box yet, and no image has been written to one.

> [!CAUTION]
> A new GL.iNet box is a router: it hands out addresses and routes traffic. **Never connect one to a customer's
> network before preparing it.** Preparing it closes its web page and, by default, its SSH access.

## Before you start

- The cloud side of the stage is deployed: [cloud.md](cloud.md).
- The box's serial is registered on your server. It is the address of the internet (WAN) port, printed on the
  label, in lowercase and without colons.
- A version of your program is published: [updates.md](updates.md).
- `aws` works in this terminal with the account of the product.

Add the operator's tool to your program once, and run it from your program's folder. It reads the product's name
from the program.

```sh
go get -tool github.com/MauricioLeon54/aldaba/cmd/aldaba
```

## One box, over a cable

1. Open `http://192.168.8.1` on the new box and set its password.
2. Connect your computer to its **LAN** port and its **WAN** port to the internet.
3. Run it, and type that password when it asks:

```sh
go tool aldaba prepare dev 0.1.0
```

It checks the signature of the version, installs it, closes the box, and says "Ready" with the serial only after
the box stopped answering. Closing removes the address server, all routing between the two ports, the maker's
remote access and password login, and turns SSH off. To prepare that box again, reset it with its button.

`-bench` keeps SSH with a key, for a box on your desk. Put your key on it first, or you lose access.

## Many boxes: a firmware image

```sh
go tool aldaba image dev 0.1.0 -chip airoha
```

It needs Docker and makes a `.bin` file with OpenWrt and your program inside. A box that starts with it is
already prepared and closed.

- **The file contains the registration certificate of the stage.** Keep it private and delete it afterwards.
- The GL-MT2500 was made with two network chips, and the image for the other one starts without internet. On a
  box with its original system, `dmesg | grep -i en8811h` finds something only on `airoha`. The other is `maxlinear`.

## The label

```sh
go tool aldaba label 94:83:c4:00:00:01
```

Makes an SVG of 62 × 29 mm with the logo of your program (or its name), the serial and a QR code of the serial. A wide
logo fits best, about three times wider than tall.

## What ends up on the box

`acme-box` is your profile's id followed by `-box`.

| File | Content |
| --- | --- |
| `/usr/bin/acme-box` | Your program |
| `/etc/init.d/acme-box` | What starts it |
| `/etc/acme-box/box.env` | The stage and the address of your AWS |
| `/etc/acme-box/claim.pem.*` | The registration certificate. The key is deleted after the first registration |
| `/etc/acme-box/device.pem.*` | The box's own certificate |
| `/etc/acme-box/release.pub.pem` | The key updates are checked with |

The box starts with the address `192.168.8.1` on its LAN port. The real one comes from your server, in the `lan`
part of the [configuration](contract.md#5-configuration).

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
