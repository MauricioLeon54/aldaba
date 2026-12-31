# Cameras

The `camera` adapter (`adapters/camera`) takes **one still picture** when the server asks, and uploads it. No video.

**Status:** tested on OpenWrt with a simulated camera and an HTTPS upload, and the login against the examples of its
standard. Not yet with a real camera.

## Settings

```json
{ "cameras": [{ "id": "dock-1", "host": "192.168.1.60", "path": "/ISAPI/Streaming/channels/101/picture" }], "uploadHost": "bucket.s3.us-east-2.amazonaws.com" }
```

Up to 32 cameras. `host` must be a private IP address, and `port` is 80 when left out. `path` is the camera's own
address for a still picture. It depends on the maker, so check it in the camera's manual. These are common:

| Maker | Path |
| --- | --- |
| Hikvision | `/ISAPI/Streaming/channels/101/picture` |
| Dahua | `/cgi-bin/snapshot.cgi?channel=1` |
| Axis | `/axis-cgi/jpg/image.cgi` |

## User and password

They are the adapter's [credentials](contract.md#7-device-credentials): never in the settings, kept only in the box's
memory, and the same for every camera of the site. Create a user on the camera that can only see pictures.

The box uses Digest login when the camera offers it, which never sends the password. A camera that offers only
Basic gets the password as plain text on the local network.

## Taking a picture

Operation `takePhoto`:

```json
{ "cameraId": "dock-1", "uploadUrl": "https://bucket.s3.us-east-2.amazonaws.com/photos/1.jpg?X-Amz-Signature=..." }
```

`uploadUrl` is a signed link for one `PUT` with `Content-Type: image/jpeg`, on `uploadHost` only. The answer arrives when
the picture is stored:

```json
{ "cameraId": "dock-1", "sizeBytes": 412345, "sha256": "..." }
```

- A camera serves one request at a time, and the box takes four pictures at once.
- Asking again takes another picture. To avoid two, the server keeps the one it has.
- At most 8 MB, and only JPEG. Anything else is an error, usually because `path` is not the right one.
- The box keeps no picture. Without internet nothing is taken.
