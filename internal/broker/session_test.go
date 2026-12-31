package broker

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/packets"
)

// The broker takes a message and drops the connection without answering, as AWS does when a box's
// connection is closed from the server.
func TestPublishStopsWaitingWhenTheConnectionDrops(t *testing.T) {
	certificates := httptest.NewTLSServer(nil)
	defer certificates.Close()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: certificates.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				for {
					packet, err := packets.ReadPacket(connection)
					if err != nil {
						return
					}
					switch packet.Type {
					case packets.CONNECT:
						_, _ = packets.NewControlPacket(packets.CONNACK).WriteTo(connection)
					case packets.PUBLISH:
						return
					}
				}
			}()
		}
	}()

	roots := x509.NewCertPool()
	roots.AddCert(certificates.Certificate())
	connected := make(chan struct{}, 10)
	session := &Session{}
	err = session.Start(t.Context(), Options{
		ServerURL:        &url.URL{Scheme: "mqtts", Host: listener.Addr().String()},
		TlsConfig:        &tls.Config{RootCAs: roots, ServerName: "example.com"},
		ClientID:         "box",
		OnConnectionUp:   func() { connected <- struct{}{} },
		OnConnectionDown: func() {},
		OnMessage:        func(string, []byte) {},
		Logger:           slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-connected:
	case <-time.After(5 * time.Second):
		t.Fatal("never connected")
	}
	startedAt := time.Now()
	if err := session.PublishJSON(context.Background(), "topic", map[string]int{"a": 1}); err == nil {
		t.Fatal("the message was never acknowledged")
	}
	if waited := time.Since(startedAt); waited > mqttOperationTimeout/2 {
		t.Errorf("waited %s for an answer that could not arrive", waited)
	}
}
