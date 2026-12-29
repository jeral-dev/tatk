package discordrpc

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testRequest struct {
	Cmd  string `json:"cmd"`
	Args struct {
		PID      int             `json:"pid"`
		Activity json.RawMessage `json:"activity"`
	} `json:"args"`
}

type activityJSON struct {
	Type       int    `json:"type"`
	Details    string `json:"details"`
	State      string `json:"state"`
	Timestamps *struct {
		Start int64 `json:"start"`
		End   int64 `json:"end"`
	} `json:"timestamps"`
	Assets *struct {
		LargeImage string `json:"large_image"`
		LargeText  string `json:"large_text"`
		SmallImage string `json:"small_image"`
	} `json:"assets"`
}

func waitRequest(t *testing.T, ch <-chan testRequest) testRequest {
	t.Helper()
	select {
	case req := <-ch:
		return req
	case <-time.After(2 * time.Second):
		t.Fatal("timeout esperando petición IPC")
		return testRequest{}
	}
}

func TestClientHandshakeActivityFallbackClearAndClose(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	reqCh := make(chan testRequest, 8)
	handshakeCh := make(chan struct{}, 1)
	doneCh := make(chan struct{})

	go func() {
		defer close(doneCh)
		defer serverConn.Close()
		op, payload, err := readFrame(serverConn)
		if err != nil {
			return
		}
		if op != opHandshake {
			t.Errorf("opcode handshake = %d", op)
			return
		}
		var hello struct {
			V        int    `json:"v"`
			ClientID string `json:"client_id"`
		}
		if err := json.Unmarshal(payload, &hello); err != nil {
			t.Errorf("handshake JSON: %v", err)
			return
		}
		if hello.V != 1 || hello.ClientID != "123456" {
			t.Errorf("handshake = %+v", hello)
		}
		if err := writeFrame(serverConn, opFrame, []byte(`{"cmd":"DISPATCH","evt":"READY"}`)); err != nil {
			return
		}
		handshakeCh <- struct{}{}
		for {
			op, payload, err := readFrame(serverConn)
			if err != nil {
				if !errors.Is(err, io.EOF) && !strings.Contains(err.Error(), "closed pipe") {
					t.Logf("fin lectura IPC: %v", err)
				}
				return
			}
			if op != opFrame {
				continue
			}
			var req testRequest
			if err := json.Unmarshal(payload, &req); err != nil {
				t.Errorf("SET_ACTIVITY JSON: %v", err)
				return
			}
			reqCh <- req
		}
	}()

	c := New(Options{
		ClientID:      "123456",
		PID:           42,
		Dial:          func() (io.ReadWriteCloser, error) { return clientConn, nil },
		RetryInterval: 20 * time.Millisecond,
	})
	c.SetEnabled(true)
	c.SetActivity(Activity{
		Details:    "Amanecer",
		State:      "Los Prismas",
		StartMs:    1700000000000,
		EndMs:      1700000003000,
		LargeImage: "https://img.example/cover.jpg",
		LargeText:  "Takt",
	})

	select {
	case <-handshakeCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout en handshake")
	}
	req := waitRequest(t, reqCh)
	if req.Cmd != "SET_ACTIVITY" || req.Args.PID != 42 {
		t.Fatalf("petición = %+v", req)
	}
	var act activityJSON
	if err := json.Unmarshal(req.Args.Activity, &act); err != nil {
		t.Fatal(err)
	}
	if act.Type != 2 || act.Details != "Amanecer" || act.State != "Los Prismas" {
		t.Fatalf("actividad = %+v", act)
	}
	if act.Timestamps == nil || act.Timestamps.Start != 1700000000000 || act.Timestamps.End != 1700000003000 {
		t.Fatalf("timestamps = %+v", act.Timestamps)
	}
	if act.Assets == nil || act.Assets.LargeImage != "https://img.example/cover.jpg" || act.Assets.LargeText != "Takt" || act.Assets.SmallImage != TaktLogoAsset {
		t.Fatalf("assets = %+v", act.Assets)
	}

	// Portada no HTTPS: se usa el asset de respaldo de Takt.
	c.SetActivity(Activity{
		Details:    "Otra",
		State:      "Artista",
		LargeImage: "http://inseguro.example/cover.jpg",
	})
	req = waitRequest(t, reqCh)
	act = activityJSON{}
	if err := json.Unmarshal(req.Args.Activity, &act); err != nil {
		t.Fatal(err)
	}
	if act.Assets == nil || act.Assets.LargeImage != TaktLogoAsset || act.Assets.SmallImage != "" {
		t.Fatalf("fallback assets = %+v", act.Assets)
	}

	// Limpiar actividad envía activity null.
	c.Clear()
	req = waitRequest(t, reqCh)
	if strings.TrimSpace(string(req.Args.Activity)) != "null" {
		t.Fatalf("clear activity = %s", req.Args.Activity)
	}

	// Volver a publicar y cerrar: Close limpia y cierra el pipe.
	c.SetActivity(Activity{Details: "Final", State: "Takt"})
	_ = waitRequest(t, reqCh)
	start := time.Now()
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("Close tardó demasiado: %v", time.Since(start))
	}
	req = waitRequest(t, reqCh)
	if strings.TrimSpace(string(req.Args.Activity)) != "null" {
		t.Fatalf("actividad al cerrar = %s", req.Args.Activity)
	}
	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("servidor IPC no terminó")
	}
}

func TestClientRetriesSilentlyWhenDiscordUnavailable(t *testing.T) {
	var dials atomic.Int32
	release := make(chan struct{})
	c := New(Options{
		ClientID: "123",
		PID:      1,
		Dial: func() (io.ReadWriteCloser, error) {
			dials.Add(1)
			return nil, errors.New("no pipe")
		},
		RetryInterval: 15 * time.Millisecond,
	})
	defer close(release)
	c.SetEnabled(true)
	c.SetActivity(Activity{Details: "Sin Discord", State: "Takt"})
	deadline := time.Now().Add(500 * time.Millisecond)
	for dials.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if dials.Load() == 0 {
		t.Fatal("el cliente debe intentar conectarse sin bloquear")
	}
	start := time.Now()
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("Close bloqueó: %v", time.Since(start))
	}
}

func TestNormalizeActivitySanitizesText(t *testing.T) {
	a := normalizeActivity(Activity{
		Details:    strings.Repeat("x", 200),
		State:      "A\nB",
		LargeImage: "ftp://no",
	})
	if len([]rune(a.Details)) != 128 {
		t.Fatalf("largo details = %d", len([]rune(a.Details)))
	}
	if a.State != "A B" {
		t.Fatalf("state = %q", a.State)
	}
	if a.LargeImage != "logo" || a.SmallImage != "" || a.LargeText != "" {
		t.Fatalf("assets fallback = %+v", a)
	}
	if p := payloadForActivity(a); p.Assets == nil || p.Assets.LargeText != "" {
		t.Fatalf("large_text no debe rellenarse automáticamente: %+v", p.Assets)
	}
	if TaktLogoAsset != "logo" {
		t.Fatalf("TaktLogoAsset = %q", TaktLogoAsset)
	}
	if DefaultClientID != "1586910612380979383" {
		t.Fatalf("DefaultClientID = %q", DefaultClientID)
	}
	p := payloadForActivity(Activity{Details: "Solo", State: "U"})
	if p.Type != 2 {
		t.Fatalf("type = %d, quiero Listening (2)", p.Type)
	}
}

func TestClientIDDefaultEnvOverrideAndOptionPrecedence(t *testing.T) {
	dial := func() (io.ReadWriteCloser, error) { return nil, errors.New("no pipe") }
	newClient := func(opts Options) *Client {
		opts.Dial = dial
		opts.RetryInterval = time.Hour
		c := New(opts)
		t.Cleanup(func() { _ = c.Close() })
		return c
	}

	t.Setenv("TAKT_DISCORD_CLIENT_ID", "")
	if c := newClient(Options{}); c.clientID != DefaultClientID {
		t.Fatalf("clientID por defecto = %q, quiero %q", c.clientID, DefaultClientID)
	}
	t.Setenv("TAKT_DISCORD_CLIENT_ID", " 1586910612380979384 ")
	if c := newClient(Options{}); c.clientID != "1586910612380979384" {
		t.Fatalf("clientID desde entorno = %q", c.clientID)
	}
	if c := newClient(Options{ClientID: " 42 "}); c.clientID != "42" {
		t.Fatalf("clientID explícito debe tener prioridad: %q", c.clientID)
	}
}
