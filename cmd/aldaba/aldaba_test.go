package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MauricioLeon54/aldaba/profile"
)

const secretKey = "-----BEGIN PRIVATE KEY-----\nsecret-4c1\n-----END PRIVATE KEY-----"

// fakeOffice answers the programs the tool runs: git, go, AWS with its bucket and signing key, and a box
// over ssh.
type fakeOffice struct {
	t           *testing.T
	key         *ecdsa.PrivateKey
	objects     map[string][]byte
	uploads     []string
	box         map[string]string
	boxCommands []string
	changes     string
	model       string
	logo        []byte
	staysOpen   bool
	arguments   []string
}

func newOffice(t *testing.T) *fakeOffice {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &fakeOffice{t: t, key: key, objects: map[string][]byte{}, box: map[string]string{}, model: "GL.iNet GL-MT2500"}
}

func (office *fakeOffice) execute(_ context.Context, call call) ([]byte, error) {
	line := strings.Join(append([]string{filepath.Base(call.name)}, call.arguments...), " ")
	office.arguments = append(office.arguments, line)
	last := call.arguments[len(call.arguments)-1]
	switch {
	case strings.HasPrefix(line, "git status"):
		return []byte(office.changes), nil
	case strings.HasPrefix(line, "git rev-parse"):
		return []byte("c0ffee\n"), nil
	case strings.HasPrefix(line, "go build"):
		return nil, os.WriteFile(call.arguments[slices.Index(call.arguments, "-o")+1], []byte("program "+strings.Join(call.environment, " ")), 0o700)
	case line == "program -profile":
		return json.Marshal(profile.Profile{ID: "acme", DisplayName: "Acme <Box>", Logo: office.logo, Stages: []string{"dev", "prod"}})
	case strings.HasPrefix(line, "go -C "):
		return nil, nil
	case strings.HasPrefix(line, "aws sts"):
		return []byte("123456789012\n"), nil
	case strings.HasPrefix(line, "aws s3api list-objects-v2"):
		for name := range office.objects {
			if strings.Contains(name, "/"+call.arguments[slices.Index(call.arguments, "--prefix")+1]) {
				return []byte("1\n"), nil
			}
		}
		return []byte("0\n"), nil
	case strings.HasPrefix(line, "aws kms sign"):
		digest, err := os.ReadFile(strings.TrimPrefix(call.arguments[slices.Index(call.arguments, "--message")+1], "fileb://"))
		if err != nil {
			return nil, err
		}
		signature, err := ecdsa.SignASN1(rand.Reader, office.key, digest)
		return []byte(base64.StdEncoding.EncodeToString(signature)), err
	case strings.HasPrefix(line, "aws kms get-public-key"):
		der, err := x509.MarshalPKIXPublicKey(&office.key.PublicKey)
		return []byte(base64.StdEncoding.EncodeToString(der)), err
	case strings.HasPrefix(line, "aws s3 cp") && last == "-":
		contents, isThere := office.objects[call.arguments[len(call.arguments)-2]]
		if !isThere {
			return nil, errors.New("404")
		}
		return contents, nil
	case strings.HasPrefix(line, "aws s3 cp"):
		contents, err := os.ReadFile(call.arguments[len(call.arguments)-2])
		office.objects[last], office.uploads = contents, append(office.uploads, last)
		return nil, err
	case strings.HasPrefix(line, "aws ssm get-parameter"):
		return []byte(`{"certificatePem":"claim certificate","privateKey":"` + strings.ReplaceAll(secretKey, "\n", `\n`) + `"}`), nil
	case strings.HasPrefix(line, "aws iot describe-endpoint"):
		return []byte("example.iot.aws\n"), nil
	case strings.HasPrefix(line, "ssh") && strings.Contains(line, "BatchMode"):
		if office.staysOpen {
			return nil, errors.New("root@192.168.8.1: Permission denied (publickey)")
		}
		return nil, errors.New("connection refused")
	case strings.HasPrefix(line, "ssh"):
		return office.onBox(last, call.input)
	}
	office.t.Fatalf("unexpected program: %s", line)
	return nil, nil
}

func (office *fakeOffice) onBox(script string, input io.Reader) ([]byte, error) {
	office.boxCommands = append(office.boxCommands, script)
	switch {
	case strings.Contains(script, "device-tree/model"):
		return []byte(office.model), nil
	case strings.Contains(script, "eth0/address"):
		return []byte("02:00:C0:FF:EE:01\n"), nil
	case strings.Contains(script, "-version"):
		return []byte("acme-box 1.0.0\n"), nil
	case strings.Contains(script, "cat > "):
		contents, err := io.ReadAll(input)
		target := strings.TrimSuffix(strings.Fields(script[strings.Index(script, "cat > ")+6:])[0], ".new")
		office.box[target] = string(contents)
		return nil, err
	}
	return nil, nil
}

func (office *fakeOffice) run(arguments ...string) (string, error) {
	var output bytes.Buffer
	err := run(office.t.Context(), tool{output: &output, execute: office.execute}, arguments)
	return output.String(), err
}

func TestAVersionIsPublishedOnceWithItsManifestLast(t *testing.T) {
	office := newOffice(t)
	if _, err := office.run("release", "1.0.0", "-notes", "first"); err != nil {
		t.Fatal(err)
	}
	const bucket = "s3://acme-box-releases-123456789012/agent/1.0.0/"
	if !slices.Equal(office.uploads, []string{bucket + "acme-box-linux-arm64", bucket + "manifest.json"}) {
		t.Errorf("uploads %v", office.uploads)
	}
	if program := string(office.objects[bucket+"acme-box-linux-arm64"]); !strings.Contains(program, "GOOS=linux GOARCH=arm64") {
		t.Errorf("built %q", program)
	}
	if _, err := office.run("release", "1.0.0"); err == nil || !strings.Contains(err.Error(), "never replaced") {
		t.Errorf("a published version must stay as it is: %v", err)
	}
	office.changes = " M main.go"
	if _, err := office.run("release", "1.0.1"); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Errorf("a version must come from a commit: %v", err)
	}
	if _, err := office.run("release", "latest"); err == nil {
		t.Error("a version must be a version")
	}
}

func TestABoxIsPreparedInOrderAndClosedLast(t *testing.T) {
	office := newOffice(t)
	if _, err := office.run("release", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	output, err := office.run("prepare", "dev", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "0200c0ffee01") {
		t.Errorf("the serial to register is missing: %s", output)
	}
	if office.box["/etc/acme-box/claim.pem.key"] != secretKey || office.box["/etc/acme-box/box.env"] != "ALDABA_STAGE=dev\nALDABA_MQTT_URL=mqtts://example.iot.aws:8883\n" || !strings.Contains(office.box["/etc/init.d/acme-box"], "/usr/bin/acme-box") {
		t.Errorf("unexpected files: %q", office.box)
	}
	// The settings first, where an error is seen; then applying them. The last command ends the session.
	closing := office.boxCommands[len(office.boxCommands)-3 : len(office.boxCommands)-1]
	if !strings.HasPrefix(closing[0], "ALDABA_FIRST_BOOT=1") || !strings.HasSuffix(closing[1], "&") || strings.Contains(strings.Join(office.boxCommands, " "), "BENCH") {
		t.Errorf("closing the box must be the last thing: %q", office.boxCommands)
	}
	office.staysOpen = true
	if output, err := office.run("prepare", "dev", "1.0.0"); err == nil || !strings.Contains(err.Error(), "NOT closed") || strings.Contains(output, "Ready") {
		t.Errorf("a box that still answers must not be called ready: %v %s", err, output)
	}
	// Anybody on this computer can read a program's arguments.
	if all := strings.Join(office.arguments, "\n"); strings.Contains(all, "secret-4c1") || strings.Contains(all, "claim certificate") {
		t.Error("a secret is in a program's arguments")
	}
}

func TestNothingIsInstalledWhenSomethingIsWrong(t *testing.T) {
	cases := map[string]struct {
		breakIt   func(office *fakeOffice)
		arguments []string
		want      string
	}{
		"another device":       {func(office *fakeOffice) { office.model = "Some Router" }, []string{"prepare", "dev", "1.0.0"}, "nothing was changed"},
		"a changed program":    {func(office *fakeOffice) { office.change("acme-box-linux-arm64", "x") }, []string{"prepare", "dev", "1.0.0"}, "sha256"},
		"another signing key":  {func(office *fakeOffice) { office.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader) }, []string{"prepare", "dev", "1.0.0"}, "signature"},
		"an unknown stage":     {func(*fakeOffice) {}, []string{"prepare", "qa", "1.0.0"}, "no stage"},
		"an unknown version":   {func(*fakeOffice) {}, []string{"prepare", "dev", "2.0.0"}, "not published"},
		"an image for no chip": {func(*fakeOffice) {}, []string{"image", "dev", "1.0.0"}, "airoha or maxlinear"},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			office := newOffice(t)
			if _, err := office.run("release", "1.0.0"); err != nil {
				t.Fatal(err)
			}
			testCase.breakIt(office)
			if _, err := office.run(testCase.arguments...); err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Errorf("got %v", err)
			}
			if len(office.box) != 0 {
				t.Errorf("files on the box: %v", office.box)
			}
		})
	}
}

func (office *fakeOffice) change(suffix string, contents string) {
	for name := range office.objects {
		if strings.HasSuffix(name, suffix) {
			office.objects[name] = []byte(contents)
		}
	}
}

func TestTheLabelNamesTheProductAndTheBox(t *testing.T) {
	office := newOffice(t)
	path := filepath.Join(t.TempDir(), "label.svg")
	if _, err := office.run("label", "02:00:C0:FF:EE:01", "-o", path); err != nil {
		t.Fatal(err)
	}
	label, _ := os.ReadFile(path)
	if !strings.Contains(string(label), "Acme &lt;Box&gt;") || !strings.Contains(string(label), "0200 c0ff ee01") {
		t.Errorf("label %s", label)
	}
	for _, arguments := range [][]string{{"label", "123"}, {"label", "0200c0ffee01", "-color", `red" onload="x`}, {"label"}, {"unknown"}, {}} {
		if _, err := office.run(arguments...); err == nil {
			t.Errorf("%v: expected an error", arguments)
		}
	}
}

func TestSecretFilesArePackedPrivate(t *testing.T) {
	packed, err := packFiles([]boxFile{{"/usr/bin/acme-box", 0o755, []byte("x")}, {"/etc/acme-box/claim.pem.key", 0o600, []byte("k")}, {"/etc/banner", 0o644, nil}})
	if err != nil {
		t.Fatal(err)
	}
	modes := map[string]int64{}
	for reader := tar.NewReader(packed); ; {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, isRepeated := modes[header.Name]; isRepeated || header.Uid != 0 {
			t.Errorf("%s: repeated or not root's", header.Name)
		}
		modes[header.Name] = header.Mode
	}
	for name, want := range map[string]int64{"etc/": 0o755, "etc/acme-box/": 0o700, "etc/acme-box/claim.pem.key": 0o600, "usr/bin/acme-box": 0o755} {
		if modes[name] != want {
			t.Errorf("%s: mode %o, want %o", name, modes[name], want)
		}
	}
}

func TestTheLabelCarriesTheProductsLogo(t *testing.T) {
	const logo = `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 4 1"><rect width="4" height="1"/></svg>`
	office := newOffice(t)
	office.logo = []byte(logo)
	path := filepath.Join(t.TempDir(), "label.svg")
	if _, err := office.run("label", "0200c0ffee01", "-o", path); err != nil {
		t.Fatal(err)
	}
	if label, _ := os.ReadFile(path); !strings.Contains(string(label), base64.StdEncoding.EncodeToString([]byte(logo))) || strings.Contains(string(label), "Acme") {
		t.Errorf("label %s", label)
	}
	for _, broken := range []string{"<svg><rect></svg>", "<html><svg/></html>"} {
		office.logo = []byte(broken)
		if _, err := office.run("label", "0200c0ffee01", "-o", path); err == nil {
			t.Errorf("%s: a broken logo leaves an empty label", broken)
		}
	}
}

func TestANewProductIsReadyToBuild(t *testing.T) {
	office := newOffice(t)
	directory := t.TempDir()
	logo := filepath.Join(directory, "brand.svg")
	_ = os.WriteFile(logo, []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0o600)
	target := filepath.Join(directory, "acme-box")
	arguments := []string{"new", "acme", "-name", `Acme "Box"`, "-logo", logo, "-color", "#12203A", "-stages", "dev,prod", "-o", target}
	if _, err := office.run(arguments...); err != nil {
		t.Fatal(err)
	}
	program, _ := os.ReadFile(filepath.Join(target, "main.go"))
	for _, want := range []string{"//go:embed logo.svg", `"Acme \"Box\""`, `"#12203A"`, `[]string{"dev", "prod"}`, "printer.New()"} {
		if !strings.Contains(string(program), want) {
			t.Errorf("%s is missing:\n%s", want, program)
		}
	}
	if _, err := os.Stat(filepath.Join(target, "logo.svg")); err != nil {
		t.Error(err)
	}
	if _, err := office.run(arguments...); err == nil {
		t.Error("a folder that exists must stay as it is")
	}
	for _, wrong := range [][]string{{"new", "Acme"}, {"new", "acme", "-stages", ""}, {"new", "acme", "-color", "red"}, {"new"}} {
		if _, err := office.run(append(wrong, "-o", filepath.Join(directory, "wrong"))...); err == nil {
			t.Errorf("%v: expected an error", wrong)
		}
	}
	if _, err := os.Stat(filepath.Join(directory, "wrong")); err == nil {
		t.Error("a refused product left a folder behind")
	}
}
