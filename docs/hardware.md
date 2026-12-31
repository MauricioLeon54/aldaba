# Choosing a box

The program is one Linux file. It is not tied to a brand, so a product can change box, or use several.

**Status:** designed for the GL.iNet GL-MT2500 and tested with OpenWrt in containers. **No physical box has run it yet**,
so every row below comes from published specifications, checked on 2026-12-30.

## What a box needs

| Need | Why |
| --- | --- |
| 64-bit ARM processor | The tool builds only for it |
| OpenWrt with an official, current version | `prepare` and the service use OpenWrt's own tools, and an old system stops getting security fixes |
| Internet port named `eth0` | Its address is the box's serial |
| Second port named `eth1`, only for sites with two networks | A site with one network uses the internet port for everything |
| Storage that survives a power cut (eMMC is better than a card) | It keeps the certificate and the jobs waiting |
| No Wi-Fi, or Wi-Fi turned off | Fewer ways in. Nothing here uses it |

## Boxes

"Official" means that the box is in the release list of OpenWrt 25.12.6.

| Box | Ports | Official OpenWrt | Fits | Watch out |
| --- | --- | --- | --- | --- |
| **GL.iNet GL-MT2500 / MT2500A** (Brume 2) | 2 | Yes, one image per network chip | **The one we design for.** No Wi-Fi, metal case on the A | Its own firmware is old: see [the firmware image](install.md#many-boxes-a-firmware-image) |
| **FriendlyElec NanoPi R3S** | 2 | Yes | Best second option: no Wi-Fi, eMMC and metal case as options | Confirm which port is `eth0` |
| FriendlyElec NanoPi R2S Plus | 2 | Yes | Like the R3S, with an older processor | The same |
| OpenWrt One | 2 | Yes, made by the project itself | Long support, clock battery, power over the network cable | Has Wi-Fi: turn it off |
| GL.iNet GL-MT3000 (Beryl AX) | 2 | Yes | Easy to buy | A travel router with Wi-Fi: turn it off |
| Raspberry Pi 4 | 1 | Yes | A desk or a pilot | One port, and usually a card for storage |
| GL.iNet GL-MT5000 (Brume 3) | 3 | **No**: only the maker's firmware | Wait for official support | More power than a box needs |

## What works on any of them today

- `release` and updates: the same file for all.
- `prepare`: meant for any of them with OpenWrt and SSH, but written and tested against the GL-MT2500's system.
- `image`: **only the GL-MT2500**.

## Trying a new one

1. On its OpenWrt, `cat /sys/class/net/eth0/address` must be the address of the internet port.
2. `go tool aldaba prepare <stage> <version> -bench` on your desk, never on a customer's network.
3. Turn its power off while it works, several times. It must come back alone.
4. Restart, update and revoke it from your server.
5. Write here what you found.
