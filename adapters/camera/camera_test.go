package camera

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MauricioLeon54/aldaba/adapter"
)

var picture = append([]byte{0xff, 0xd8, 0xff, 0xe0}, bytes.Repeat([]byte("photo"), 1000)...)

type fixture struct {
	service *service
	upload  *httptest.Server
	stored  atomic.Pointer[[]byte]
}

// newFixture is a box with one camera and a place that takes the pictures.
func newFixture(t *testing.T, serve http.HandlerFunc, credentials *adapter.Credentials) *fixture {
	t.Helper()
	camera := httptest.NewServer(serve)
	t.Cleanup(camera.Close)
	created := &fixture{}
	created.upload = httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		if request.Method != http.MethodPut || request.Header.Get("Content-Type") != "image/jpeg" || request.URL.RawQuery != "signature=s3cr3t" {
			writer.WriteHeader(http.StatusForbidden)
			return
		}
		created.stored.Store(&body)
	}))
	t.Cleanup(created.upload.Close)
	host := strings.TrimPrefix(created.upload.URL, "https://")
	configured, err := configure(json.RawMessage(fmt.Sprintf(`{"cameras":[{"id":"dock-1","host":"10.0.0.1","path":"/picture?channel=1"}],"uploadHost":%q}`, host)), adapter.Access{Credentials: func() *adapter.Credentials { return credentials }})
	if err != nil {
		t.Fatal(err)
	}
	created.service = configured.(*service)
	// Tests serve on loopback, which the settings rightly refuse, and with their own certificate.
	created.service.cameras["dock-1"].address = strings.TrimPrefix(camera.URL, "http://")
	created.service.client.Transport = created.upload.Client().Transport
	return created
}

func (fixture *fixture) take(ctx context.Context) (any, error) {
	body, _ := json.Marshal(photoBody{CameraID: "dock-1", UploadURL: fixture.upload.URL + "/photo.jpg?signature=s3cr3t"})
	return fixture.service.Handle(ctx, adapter.Request{Operation: "takePhoto", Body: body})
}

func TestAPhotoIsTakenAndUploaded(t *testing.T) {
	fixture := newFixture(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.RequestURI() != "/picture?channel=1" {
			t.Errorf("asked for %s", request.URL)
		}
		_, _ = writer.Write(picture)
	}, nil)
	answer, err := fixture.take(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := answer.(taken); got.CameraID != "dock-1" || got.SizeBytes != len(picture) || len(got.SHA256) != 64 {
		t.Errorf("got %+v", got)
	}
	if stored := fixture.stored.Load(); stored == nil || !bytes.Equal(*stored, picture) {
		t.Error("the picture did not arrive whole")
	}
	if health := fixture.service.Check(t.Context()); !health[0].Reachable || health[0].ID != "dock-1" {
		t.Errorf("got %+v", health)
	}
}

// The example of RFC 7616, section 3.9.1: both algorithms, worked out by its authors.
func TestDigestMatchesTheStandard(t *testing.T) {
	credentials := adapter.Credentials{Username: "Mufasa", Password: "Circle of Life"}
	for algorithm, want := range map[string]string{
		"MD5":     "8ca523f5e9506fed4657c9700eebdbec",
		"SHA-256": "753927fa0e85d155564e2e272a28d1802ca10daf4496794697cf8db5856cb6c1",
	} {
		challenge := readParameters(`realm="http-auth@example.org", qop="auth, auth-int", algorithm=` + algorithm + `, nonce="7ypf/xlj9XXwfDPEoM4URrv/xwf94BcCAzFZH4GiTo0v", opaque="FQhe/qaU925kfnzjCev0ciny7QMkPqMAFRtzCUYo5tdS"`)
		answer, isSupported := answerDigest(challenge, credentials, "/dir/index.html", "f2/wE4q74E6zIJEtWaHKaf5wv/H5QzzpXusqGemxURZJ")
		if !isSupported || !strings.Contains(answer, `response="`+want+`"`) {
			t.Errorf("%s: %s", algorithm, answer)
		}
	}
}

func TestTheCameraSaysHowItWantsThePassword(t *testing.T) {
	credentials := adapter.Credentials{Username: "operator", Password: "pw-9f3c1e"}
	cases := map[string]struct {
		challenges []string
		accepts    func(authorization string) bool
		want       string
	}{
		"digest before basic": {[]string{`Basic realm="cam"`, `Digest realm="cam", nonce="n1", qop="auth"`}, func(authorization string) bool { return strings.HasPrefix(authorization, "Digest ") }, ""},
		"old digest":          {[]string{`Digest realm="cam", nonce="n1"`}, func(authorization string) bool { return !strings.Contains(authorization, "cnonce") }, ""},
		"basic only":          {[]string{`Basic realm="cam"`}, func(authorization string) bool { return strings.HasPrefix(authorization, "Basic ") }, ""},
		"wrong password":      {[]string{`Digest realm="cam", nonce="n1", qop="auth"`}, func(string) bool { return false }, "does not accept"},
		"something else":      {[]string{`Bearer`}, func(string) bool { return true }, "does not know"},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			fixture := newFixture(t, func(writer http.ResponseWriter, request *http.Request) {
				authorization := request.Header.Get("Authorization")
				if strings.HasPrefix(authorization, "Digest ") && strings.Contains(authorization, credentials.Password) {
					t.Error("the password was sent")
				}
				if authorization == "" || !testCase.accepts(authorization) {
					for _, challenge := range testCase.challenges {
						writer.Header().Add("WWW-Authenticate", challenge)
					}
					writer.WriteHeader(http.StatusUnauthorized)
					return
				}
				_, _ = writer.Write(picture)
			}, &credentials)
			_, err := fixture.take(t.Context())
			if (testCase.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), testCase.want)) {
				t.Errorf("got %v", err)
			}
			if err != nil && strings.Contains(err.Error(), credentials.Password) {
				t.Errorf("the password is in the error: %v", err)
			}
		})
	}
}

func TestNothingIsUploadedWhenThereIsNoPicture(t *testing.T) {
	cases := map[string]struct {
		serve http.HandlerFunc
		want  string
	}{
		"its login page": {func(writer http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(writer, "<html>") }, "JPEG"},
		"too large": {func(writer http.ResponseWriter, _ *http.Request) {
			_, _ = writer.Write(append([]byte{0xff, 0xd8, 0xff}, make([]byte, maxPhotoBytes)...))
		}, "over 8 MB"},
		"an error": {func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusServiceUnavailable) }, "HTTP 503"},
		"another place": {func(writer http.ResponseWriter, request *http.Request) {
			http.Redirect(writer, request, "http://10.9.9.9/", http.StatusFound)
		}, "HTTP 302"},
		"no password": {func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusUnauthorized) }, "has none"},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			fixture := newFixture(t, testCase.serve, nil)
			if _, err := fixture.take(t.Context()); err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Errorf("got %v", err)
			}
			if fixture.stored.Load() != nil {
				t.Error("something was uploaded")
			}
		})
	}
}

func TestTheLinkIsNeverInAnError(t *testing.T) {
	fixture := newFixture(t, func(writer http.ResponseWriter, _ *http.Request) { _, _ = writer.Write(picture) }, nil)
	fixture.upload.Close()
	if _, err := fixture.take(t.Context()); err == nil || strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("got %v", err)
	}
}

func TestACameraServesOneAtATimeAndGivesUpInTime(t *testing.T) {
	var open, most atomic.Int32
	fixture := newFixture(t, func(writer http.ResponseWriter, _ *http.Request) {
		most.Store(max(most.Load(), open.Add(1)))
		time.Sleep(20 * time.Millisecond)
		open.Add(-1)
		_, _ = writer.Write(picture)
	}, nil)
	done := make(chan error, 5)
	for range cap(done) {
		go func() { _, err := fixture.take(t.Context()); done <- err }()
	}
	for range cap(done) {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if most.Load() != 1 {
		t.Errorf("%d at once", most.Load())
	}
	fixture.service.cameras["dock-1"].turn <- struct{}{}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := fixture.take(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
}

func TestWhatIsNotAllowedIsRejected(t *testing.T) {
	fixture := newFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("the camera was asked") }, nil)
	host := strings.TrimPrefix(fixture.upload.URL, "https://")
	for _, body := range []string{
		`{}`, `{"cameraId":"dock-2","uploadUrl":"https://` + host + `/x"}`, `{"cameraId":"dock-1","uploadUrl":"https://evil.example/x"}`,
		`{"cameraId":"dock-1","uploadUrl":"http://` + host + `/x"}`, `{"cameraId":"dock-1","uploadUrl":"https://u:p@` + host + `/x"}`,
		`{"cameraId":"dock-1","uploadUrl":"https://` + host + `/x","host":"10.0.0.9"}`,
	} {
		if _, err := fixture.service.Handle(t.Context(), adapter.Request{Body: json.RawMessage(body)}); !errors.Is(err, adapter.ErrRejected) {
			t.Errorf("%s: got %v", body, err)
		}
	}
	for _, settings := range []string{
		`{}`, `{"cameras":[],"uploadHost":"h"}`, `{"cameras":[{"id":"a","host":"10.0.0.1","path":"/p"}]}`,
		`{"cameras":[{"id":"a","host":"8.8.8.8","path":"/p"}],"uploadHost":"h"}`, `{"cameras":[{"id":"a","host":"10.0.0.1","path":"http://x/p"}],"uploadHost":"h"}`,
		`{"cameras":[{"id":"a","host":"10.0.0.1","path":"//x/p"}],"uploadHost":"h"}`, `{"cameras":[{"id":"a","host":"10.0.0.1","path":"p"}],"uploadHost":"h"}`,
		`{"cameras":[{"id":"a","host":"10.0.0.1","port":70000,"path":"/p"}],"uploadHost":"h"}`,
		`{"cameras":[{"id":"a","host":"10.0.0.1","path":"/p"},{"id":"a","host":"10.0.0.2","path":"/p"}],"uploadHost":"h"}`,
	} {
		if _, err := configure(json.RawMessage(settings), adapter.Access{}); err == nil {
			t.Errorf("expected %s to be refused", settings)
		}
	}
}
