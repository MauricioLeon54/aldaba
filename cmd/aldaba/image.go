package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/MauricioLeon54/aldaba/deploy/openwrt"
)

// The pinned base system. The checksum is the one OpenWrt publishes for its ImageBuilder.
const (
	openwrtVersion     = "25.12.5"
	imageBuilderSHA256 = "7fb6cf626582ebcbfb46974da48c1eae577213f38879eaf6b1d982041e843461"
)

// boardByChip: the GL-MT2500 was made with two network chips. Each image installs on both and the wrong
// one starts without internet, so the person has to say which box it is for.
var boardByChip = map[string]string{"airoha": "glinet_gl-mt2500-airoha", "maxlinear": "glinet_gl-mt2500"}

const networkScriptPath = "/usr/libexec/aldaba/box-network.sh"

// image builds a firmware that is this product's box from its first start.
func (tool tool) image(ctx context.Context, stage string, version string, chip string, directory string) error {
	board, isKnown := boardByChip[chip]
	if !isKnown {
		return errors.New("-chip must be airoha or maxlinear. On a box with its original system, `dmesg | grep -i en8811h` finds something only on airoha")
	}
	product, err := tool.readProfileFor(ctx, stage, version)
	if err != nil {
		return err
	}
	files, err := tool.boxFiles(ctx, product, stage, version)
	if err != nil {
		return err
	}
	name := product.ServiceName()
	files = append(files,
		boxFile{networkScriptPath, 0o755, openwrt.NetworkScript},
		// Runs once, before any service, and is deleted by the system when it succeeds.
		boxFile{"/etc/uci-defaults/99-" + name, 0o755, fmt.Appendf(nil, "ALDABA_FIRST_BOOT=1 ALDABA_LAN_IP=%s sh %s\n", firstLanAddress, networkScriptPath)},
		boxFile{"/lib/upgrade/keep.d/" + name, 0o644, fmt.Appendf(nil, "/etc/%s/\n", name)},
		boxFile{"/etc/aldaba-image-release", 0o644, fmt.Appendf(nil, "%s-openwrt-%s-%s\n", name, openwrtVersion, chip)},
	)
	overlay, err := packFiles(files)
	if err != nil {
		return err
	}

	tag := "aldaba-imagebuilder:" + openwrtVersion
	tool.say("preparing OpenWrt %s (the first time it downloads 540 MB)", openwrtVersion)
	if _, err := tool.execute(ctx, call{name: "docker", input: bytes.NewReader(openwrt.ImageBuilder), arguments: []string{"build", "--platform", "linux/amd64", "-q", "-t", tag, "--build-arg", "OPENWRT_VERSION=" + openwrtVersion, "--build-arg", "IMAGEBUILDER_SHA256=" + imageBuilderSHA256, "-"}}); err != nil {
		return err
	}
	tool.say("building the image for %s", board)
	// The files go in and the image comes out through the pipe: no folder of this computer is shared.
	const script = `set -e
mkdir /tmp/files /tmp/bin
tar -C /tmp/files -xf -
make image PROFILE="$0" FILES=/tmp/files BIN_DIR=/tmp/bin EXTRA_IMAGE_NAME="$1" DISABLED_SERVICES=dropbear >&2
cat /tmp/bin/*-"$0"-squashfs-sysupgrade.bin`
	built, err := tool.execute(ctx, call{name: "docker", input: overlay, arguments: []string{"run", "-i", "--rm", "--platform", "linux/amd64", tag, "sh", "-c", script, board, name + "-" + stage}})
	if err != nil {
		return err
	}
	if len(built) < 1<<20 {
		return errors.New("OpenWrt did not produce an image")
	}
	file := fmt.Sprintf("%s-%s-%s-openwrt%s-%s.bin", name, stage, version, openwrtVersion, chip)
	destination := filepath.Join(directory, file)
	if err := os.WriteFile(destination, built, 0o600); err != nil {
		return err
	}
	digest := sha256.Sum256(built)
	tool.say("wrote %s\nsha256 %s\nThis file contains the registration certificate of %s: keep it private and delete it when you finish.", destination, hex.EncodeToString(digest[:]), stage)
	return nil
}

// packFiles is a tar of the files, owned by root, with their folders. The configuration folder is private.
func packFiles(files []boxFile) (io.Reader, error) {
	var packed bytes.Buffer
	writer := tar.NewWriter(&packed)
	written := map[string]bool{}
	for _, file := range files {
		relative := strings.TrimPrefix(file.path, "/")
		parts := strings.Split(path.Dir(relative), "/")
		for index := range parts {
			folder := path.Join(parts[:index+1]...)
			if written[folder] {
				continue
			}
			written[folder] = true
			mode := int64(0o755)
			if file.mode == 0o600 && index == len(parts)-1 {
				mode = 0o700
			}
			if err := writer.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: folder + "/", Mode: mode}); err != nil {
				return nil, err
			}
		}
		if err := writer.WriteHeader(&tar.Header{Name: relative, Mode: file.mode, Size: int64(len(file.contents))}); err != nil {
			return nil, err
		}
		if _, err := writer.Write(file.contents); err != nil {
			return nil, err
		}
	}
	return &packed, writer.Close()
}
