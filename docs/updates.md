# Updates

## What the box does

Your server sends an `updateAgent` command with the version, a download link, a SHA-256 checksum and a
signature. The box:

1. Downloads the program and checks the checksum and the signature.
2. **Runs it once** to see that it starts on this box, and that it is the right product and version.
3. Keeps the current program aside, installs the new one and restarts.
4. Reports success only after the new program has connected. If it cannot within two minutes, or starts three
   times without connecting, the box goes back to the previous one and says why.

## What you do

```sh
go tool aldaba release 0.2.0 -notes "Faster printing"
```

Run it from the folder of your program, with everything committed and the
[tool added](install.md#before-you-start). It builds the program, signs it with the
product's key in AWS KMS, checks it as a box would, and uploads it with a `manifest.json` that has everything
the update command needs. A published version is never replaced.

Then send the command to a few test boxes first, and to the rest later.

To release from GitHub Actions, give the job an AWS role that may read and write the release bucket and sign
with the key, and run the same command.

Each product signs with its own key. A box never accepts another product's program.

## What needs a release

| Change | Release? |
| --- | --- |
| A device's address, a new printer | No, it is configuration |
| A new adapter or operation | Yes |
| The meaning of the light | Yes |

## The operating system

Replacing OpenWrt itself is not automated. The box has no second copy to go back to, so a failure can need a
visit.

## Versions of this library

Semantic versions, listed in [Releases](https://github.com/MauricioLeon54/aldaba/releases). While they start with `0.`, a minor version may change the Go API or the
messages. A product stays on its version until you change it:

```sh
go get github.com/MauricioLeon54/aldaba@latest && go mod tidy
```

That changes nothing on the boxes until you publish a version of your program.
