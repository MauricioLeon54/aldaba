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

There is no release tool yet. A release is:

1. Build the program with its version (see [preparing a box](install.md)).
2. Sign the SHA-256 digest with your key. `deploy/aws/shared.yml` creates one in AWS KMS, so the private key never
   leaves AWS.
3. Upload it to the release bucket.
4. Send the command to a few test boxes first, then to the rest.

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

Semantic versions. While they start with `0.`, a minor version may change the Go API or the messages.
