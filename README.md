<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/wordmark-dark.svg">
    <img src="docs/brand/wordmark.svg" alt="Aldaba" width="380">
  </picture>
</p>

<p align="center">
  <strong>The small box at your customer's door.</strong><br>
  It lets your cloud service use the printers and devices on a customer's site, without opening their network.
</p>

<p align="center">
  <a href="https://github.com/MauricioLeon54/aldaba/actions/workflows/check.yml"><img src="https://github.com/MauricioLeon54/aldaba/actions/workflows/check.yml/badge.svg" alt="Check"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-12203A" alt="MIT license"></a>
  <img src="https://img.shields.io/badge/status-early-E8A33D" alt="Status: early">
</p>

An *aldaba* is a door knocker in Spanish. It sits at the door, and only what is allowed gets through.

> [!WARNING]
> **Early version.** It works against real AWS, running on OpenWrt in a container. It has not run on a real box or
> with a real printer yet. Do not use it in production.

## The problem

Your service runs in the cloud. Your customer's printer sits on their own network, where your servers cannot
reach it. The usual ways out are bad ones: open a port on their network, install a VPN, or leave a computer on
with an app that somebody closes.

## What Aldaba does

You leave a small, cheap Linux box on the site. It opens **one outgoing connection** to your cloud and waits.
When your server asks for something on a short list of allowed operations, the box does it and reports how it
ended.

```mermaid
flowchart LR
  server["Your server"] <--> aws["AWS IoT Core"]
  aws <-- "one outgoing connection" --> box
  subgraph site["Customer's network · nothing is opened"]
    box["Aldaba box"] --> printers["Printers"]
    box --> services["Local HTTP services"]
    box --> yours["Your own adapter"]
  end
```

Aldaba is a Go library. This starts a product with your name and your logo:

```sh
go run github.com/MauricioLeon54/aldaba/cmd/aldaba@latest new acme -name "Acme Box" -logo logo.svg
```

It writes a small program that you then complete with the devices you need:

```go
//go:embed logo.svg
var logo []byte

func main() {
	aldaba.Main(
		profile.Profile{ID: "acme", DisplayName: "Acme Box", Logo: logo, Stages: []string{"dev", "prod"}},
		printer.New(),
		camera.New(),
	)
}
```

```sh
cd acme-box && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "-s -w" -o acme-box .
```

That one file becomes a single program of about 8 MB with everything below included:

| | |
| --- | --- |
| **Registers itself** | A new box gets its own certificate the first time it has internet. Nobody types anything on site |
| **Takes its settings from the server** | Applied whole or not at all. A bad network address undoes itself |
| **Reports its health** | Every minute: memory, temperature, and whether each device answers |
| **Updates safely** | Signed releases, tested before installing, with automatic return to the previous one |
| **Accepts a few commands** | Restart, check the devices, collect diagnostics. Never "run this command" |
| **Tells the technician** | One light: all good, a device is missing, or no internet |
| **Has an emergency door** | A shell for at most 60 minutes, with no port open |

### Printing you can trust

The printer adapter never prints a job twice by itself, and never claims more than it knows:

- **Completed** means the printer confirmed every byte, not that the data left the box.
- **Uncertain** means something may be on paper. A person looks before printing again.
- Jobs wait while a printer is off, and survive a restart.

Details: [printing](docs/printing.md).

## Scope

**It is for** companies that sell a cloud service and need to reach devices at many small sites: shops,
restaurants, warehouses, workshops, clinics.

**What it includes**

- The program that runs on the box, and three adapters: network printers, cameras (still pictures) and local HTTP
  services.
- The messages between box and server, as [JSON Schema with examples](contract).
- AWS templates for the permissions, the registration and the message rules.
- Scripts that turn an OpenWrt router into a locked-down box.

**What it does not include, and you have to build**

- Your server's side: which boxes exist, where each one is, and what to do with each result.
- The screens to manage them.

**What it will not do**

- Be a VPN or a proxy. A message can never carry the address of a device.
- Run arbitrary commands sent from the cloud.
- Draw tickets. It sends finished bytes; the design is yours.
- Move video.
- Replace a point of sale or an offline mode. Without internet, the box receives nothing new.

## Limits

| | |
| --- | --- |
| **Cloud** | AWS IoT Core only |
| **Box** | Linux with OpenWrt. Designed for the GL.iNet GL-MT2500: two network ports, no Wi-Fi, no Bluetooth. [Others fit too](docs/hardware.md) |
| **Printers** | By network cable or Wi-Fi, raw TCP (port 9100). Not USB or Bluetooth |
| **Message size** | 128 KB, an AWS limit. Larger tickets are downloaded, up to 2 MB |
| **Waiting jobs** | 100 per printer, at most one hour each |
| **After a power cut** | Waiting jobs go back to the server. The box has no clock battery and cannot know how old they are |
| **Order** | Requests sent at the same time can arrive in any order |

## Try it

You need Go 1.26 or later. The tests start a simulated cloud, so no AWS account is needed:

```sh
git clone https://github.com/MauricioLeon54/aldaba && cd aldaba
go test ./...
```

On Linux they also run the real compiled program: it registers, prints, is killed with a ticket waiting, prints
it once after restarting, and updates itself.

To publish versions, prepare boxes, make firmware images and print labels there is one command, `cmd/aldaba`:
follow [preparing a box](docs/install.md) and [the cloud side](docs/cloud.md).

## Write your own adapter

An adapter is a name, a closed list of operations and a function that checks its settings.
[`adapters/httprelay`](adapters/httprelay/httprelay.go) is a complete one in a single file.

```go
adapter.Adapter{
	Name:       "scale",
	Operations: []string{"weigh"},
	Configure: func(settings json.RawMessage, access adapter.Access) (adapter.Service, error) {
		// Check the settings here. Do not touch the network yet.
	},
}
```

The box calls `Handle` for each operation and `Check` for the health report. An adapter that also implements
`Run` can send events on its own, such as sensor readings.

## Find your way

| Folder | What is there |
| --- | --- |
| [`adapter`](adapter), [`profile`](profile) | What your program uses |
| [`adapters`](adapters) | Ready-made adapters |
| [`contract`](contract) | Every message, as JSON Schema with an example |
| [`cmd`](cmd) | A demo box, the operator's tool, and the emergency tool |
| [`deploy`](deploy) | AWS templates and OpenWrt scripts |
| [`internal`](internal) | How the box works inside |

| Read | For |
| --- | --- |
| [Architecture](docs/architecture.md) | How it is built, and why |
| [Contract](docs/contract.md) | The exact messages, to write your server |
| [Printing](docs/printing.md) | Jobs, results and what happens when something fails |
| [Cameras](docs/cameras.md) | One still picture, when the server asks |
| [Cloud](docs/cloud.md) | AWS: what to deploy, what to write, what it costs |
| [Choosing a box](docs/hardware.md) | What a box needs, and which ones fit |
| [Preparing a box](docs/install.md) | From a new router to a working box |
| [Updates](docs/updates.md) | How a new version reaches the boxes |

## What comes next

1. Run it on a real box, with real printers.
2. Run the camera adapter with real cameras.
3. An adapter for sensors that must not lose readings.

## Contributing and security

Ideas, problems and real printers are welcome: see [CONTRIBUTING](CONTRIBUTING.md). Found a security problem?
Please [report it in private](SECURITY.md).

## License

[MIT](LICENSE) © Mauricio León. The name and logo identify this project; please do not use them for a modified
version.
