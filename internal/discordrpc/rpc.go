// Package discordrpc implementa un cliente mínimo de Discord Rich Presence
// por IPC local, en Go puro y sin CGO. Todo el trabajo de E/S ocurre en una
// goroutine propia: la UI solo publica el estado deseado y nunca se bloquea si
// Discord no está abierto.
package discordrpc

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	// DefaultClientID es el ID de aplicación de Discord usado por Takt.
	// Puede sobreescribirse con TAKT_DISCORD_CLIENT_ID sin recompilar.
	DefaultClientID = "1586910612380979383"
	// TaktLogoAsset es la clave del asset de logo de Takt en Discord. Se usa
	// como small_image con portadas HTTPS y como large_image de respaldo.
	TaktLogoAsset = "logo"

	opHandshake = 0
	opFrame     = 1
	opClose     = 2
	opPing      = 3
	opPong      = 4

	maxFrameSize     = 1 << 20
	defaultRetry     = 5 * time.Second
	handshakeTimeout = 2 * time.Second
	closeTimeout     = 800 * time.Millisecond
)

// Activity describe la actividad que se publica en Discord. Se envía siempre
// como Listening (type 2).
type Activity struct {
	Details    string
	State      string
	StartMs    int64
	EndMs      int64
	LargeImage string
	LargeText  string
	SmallImage string
}

// Options configura New.
type Options struct {
	ClientID      string
	PID           int
	Dial          func() (io.ReadWriteCloser, error)
	RetryInterval time.Duration
}

// Client mantiene la conexión IPC en segundo plano y aplica el último estado
// deseado. Sus métodos públicos son seguros para llamar desde la UI y no
// bloquean.
type Client struct {
	clientID string
	pid      int
	dial     func() (io.ReadWriteCloser, error)
	retry    time.Duration

	mu       sync.Mutex
	enabled  bool
	desired  *Activity
	version  uint64
	wake     chan struct{}
	stop     chan struct{}
	done     chan struct{}
	closeOne sync.Once
	closeErr error
}

var nonceSeq atomic.Uint64

// New crea el cliente y arranca su goroutine de IPC.
func New(opts Options) *Client {
	clientID := strings.TrimSpace(opts.ClientID)
	if clientID == "" {
		clientID = strings.TrimSpace(os.Getenv("TAKT_DISCORD_CLIENT_ID"))
	}
	if clientID == "" {
		clientID = DefaultClientID
	}
	pid := opts.PID
	if pid <= 0 {
		pid = os.Getpid()
	}
	retry := opts.RetryInterval
	if retry <= 0 {
		retry = defaultRetry
	}
	dial := opts.Dial
	if dial == nil {
		dial = dialDiscordPipe
	}
	c := &Client{
		clientID: clientID,
		pid:      pid,
		dial:     dial,
		retry:    retry,
		wake:     make(chan struct{}, 1),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	go c.run()
	return c
}

// SetEnabled activa o desactiva la presencia. Al desactivarse se limpia la
// actividad y se cierra la conexión, si existía.
func (c *Client) SetEnabled(enabled bool) {
	c.mu.Lock()
	if c.enabled == enabled {
		c.mu.Unlock()
		return
	}
	c.enabled = enabled
	if !enabled {
		c.desired = nil
	}
	c.version++
	c.mu.Unlock()
	c.wakeWorker()
}

// SetActivity publica una actividad si la presencia está activada.
func (c *Client) SetActivity(activity Activity) {
	activity = normalizeActivity(activity)
	c.mu.Lock()
	if !c.enabled {
		c.mu.Unlock()
		return
	}
	c.desired = &activity
	c.version++
	c.mu.Unlock()
	c.wakeWorker()
}

// Clear retira la actividad actual.
func (c *Client) Clear() {
	c.mu.Lock()
	c.desired = nil
	c.version++
	c.mu.Unlock()
	c.wakeWorker()
}

// Close limpia la actividad, cierra la conexión y detiene la goroutine. Espera
// como máximo closeTimeout para no retrasar la salida de Takt.
func (c *Client) Close() error {
	c.closeOne.Do(func() {
		close(c.stop)
		select {
		case <-c.done:
		case <-time.After(closeTimeout):
			c.closeErr = errors.New("discordrpc: cierre tardío")
		}
	})
	return c.closeErr
}

func (c *Client) wakeWorker() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Client) wait(deadline time.Time) bool {
	var timer *time.Timer
	var timerC <-chan time.Time
	if !deadline.IsZero() {
		d := time.Until(deadline)
		if d <= 0 {
			select {
			case <-c.stop:
				return true
			default:
				return false
			}
		}
		timer = time.NewTimer(d)
		timerC = timer.C
		defer timer.Stop()
	}
	select {
	case <-c.wake:
		return false
	case <-c.stop:
		return true
	case <-timerC:
		return false
	}
}

func (c *Client) run() {
	defer close(c.done)

	var conn io.ReadWriteCloser
	var sentVersion uint64
	var lastActivity bool
	var retryAt time.Time

	cleanup := func() {
		if conn != nil {
			_ = c.sendActivity(conn, nil)
			_ = conn.Close()
			conn = nil
		}
	}

	for {
		select {
		case <-c.stop:
			cleanup()
			return
		default:
		}

		c.mu.Lock()
		enabled, desired, version := c.enabled, c.desired, c.version
		c.mu.Unlock()

		if !enabled {
			if conn != nil {
				_ = c.sendActivity(conn, nil)
				_ = conn.Close()
				conn = nil
			}
			sentVersion = version
			lastActivity = false
			retryAt = time.Time{}
			if c.wait(time.Time{}) {
				cleanup()
				return
			}
			continue
		}

		if desired == nil {
			if conn != nil && (lastActivity || sentVersion != version) {
				if err := c.sendActivity(conn, nil); err != nil {
					_ = conn.Close()
					conn = nil
				}
				sentVersion = version
				lastActivity = false
			} else if conn == nil {
				sentVersion = version
			}
			retryAt = time.Time{}
			if c.wait(time.Time{}) {
				cleanup()
				return
			}
			continue
		}

		if conn == nil {
			if !retryAt.IsZero() && time.Now().Before(retryAt) {
				if c.wait(retryAt) {
					cleanup()
					return
				}
				continue
			}
			newConn, err := c.connect()
			if err != nil {
				retryAt = time.Now().Add(c.retry)
				if c.wait(retryAt) {
					cleanup()
					return
				}
				continue
			}
			conn = newConn
			sentVersion = 0
			lastActivity = false
			retryAt = time.Time{}
			continue
		}

		if sentVersion != version || !lastActivity {
			if err := c.sendActivity(conn, desired); err != nil {
				_ = conn.Close()
				conn = nil
				sentVersion = 0
				lastActivity = false
				retryAt = time.Now().Add(c.retry)
				if c.wait(retryAt) {
					cleanup()
					return
				}
				continue
			}
			sentVersion = version
			lastActivity = true
		}
		retryAt = time.Time{}
		if c.wait(time.Time{}) {
			cleanup()
			return
		}
	}
}

func (c *Client) connect() (io.ReadWriteCloser, error) {
	conn, err := c.dial()
	if err != nil {
		return nil, err
	}
	if d, ok := conn.(interface{ SetDeadline(time.Time) error }); ok {
		_ = d.SetDeadline(time.Now().Add(handshakeTimeout))
		defer d.SetDeadline(time.Time{})
	}
	payload, err := json.Marshal(struct {
		V        int    `json:"v"`
		ClientID string `json:"client_id"`
	}{V: 1, ClientID: c.clientID})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := writeFrame(conn, opHandshake, payload); err != nil {
		_ = conn.Close()
		return nil, err
	}
	for i := 0; i < 8; i++ {
		op, data, err := readFrame(conn)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		switch op {
		case opPing:
			_ = writeFrame(conn, opPong, data)
		case opClose:
			_ = conn.Close()
			return nil, errors.New("discordrpc: Discord cerró la conexión durante el handshake")
		case opFrame:
			return conn, nil
		}
	}
	_ = conn.Close()
	return nil, errors.New("discordrpc: handshake sin respuesta")
}

type timestampsPayload struct {
	Start int64 `json:"start,omitempty"`
	End   int64 `json:"end,omitempty"`
}

type assetsPayload struct {
	LargeImage string `json:"large_image,omitempty"`
	LargeText  string `json:"large_text,omitempty"`
	SmallImage string `json:"small_image,omitempty"`
}

type activityPayload struct {
	Type       int                `json:"type"`
	Details    string             `json:"details,omitempty"`
	State      string             `json:"state,omitempty"`
	Timestamps *timestampsPayload `json:"timestamps,omitempty"`
	Assets     *assetsPayload     `json:"assets,omitempty"`
}

type setActivityArgs struct {
	PID      int `json:"pid"`
	Activity any `json:"activity"`
}

type setActivityRequest struct {
	Cmd   string          `json:"cmd"`
	Args  setActivityArgs `json:"args"`
	Nonce string          `json:"nonce"`
}

func (c *Client) sendActivity(conn io.ReadWriteCloser, activity *Activity) error {
	if d, ok := conn.(interface{ SetDeadline(time.Time) error }); ok {
		_ = d.SetDeadline(time.Now().Add(handshakeTimeout))
		defer d.SetDeadline(time.Time{})
	}
	var act any
	if activity != nil {
		act = payloadForActivity(normalizeActivity(*activity))
	}
	req := setActivityRequest{
		Cmd: "SET_ACTIVITY",
		Args: setActivityArgs{
			PID:      c.pid,
			Activity: act,
		},
		Nonce: nextNonce(),
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	return writeFrame(conn, opFrame, payload)
}

func nextNonce() string {
	return fmt.Sprintf("%d-%d", time.Now().UnixNano(), nonceSeq.Add(1))
}

func payloadForActivity(a Activity) activityPayload {
	p := activityPayload{
		Type:    2, // Listening
		Details: a.Details,
		State:   a.State,
		Assets: &assetsPayload{
			LargeImage: a.LargeImage,
			LargeText:  a.LargeText,
			SmallImage: a.SmallImage,
		},
	}
	if a.StartMs > 0 {
		ts := &timestampsPayload{Start: a.StartMs}
		if a.EndMs > a.StartMs {
			ts.End = a.EndMs
		}
		p.Timestamps = ts
	}
	return p
}

func normalizeActivity(a Activity) Activity {
	a.Details = cleanActivityText(a.Details, "")
	a.State = cleanActivityText(a.State, "")
	a.LargeText = cleanActivityText(a.LargeText, "")
	a.LargeImage = strings.TrimSpace(a.LargeImage)
	a.SmallImage = strings.TrimSpace(a.SmallImage)
	if isHTTPSURL(a.LargeImage) {
		if a.SmallImage == "" {
			a.SmallImage = TaktLogoAsset
		}
	} else {
		a.LargeImage = TaktLogoAsset
		a.SmallImage = ""
	}
	if a.StartMs < 0 {
		a.StartMs = 0
	}
	if a.EndMs <= a.StartMs {
		a.EndMs = 0
	}
	return a
}

func cleanActivityText(s, fallback string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	r := []rune(s)
	if len(r) > 128 {
		r = r[:128]
		s = strings.TrimSpace(string(r))
	}
	if utf8.RuneCountInString(s) == 1 {
		s += " "
	}
	return s
}

func isHTTPSURL(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(l, "https://") && len(l) > len("https://")
}

func writeFrame(w io.Writer, op uint32, payload []byte) error {
	if len(payload) > maxFrameSize {
		return errors.New("discordrpc: frame demasiado grande")
	}
	buf := make([]byte, 8+len(payload))
	binary.LittleEndian.PutUint32(buf[0:4], op)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(payload)))
	copy(buf[8:], payload)
	for len(buf) > 0 {
		n, err := w.Write(buf)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		buf = buf[n:]
	}
	return nil
}

func readFrame(r io.Reader) (uint32, []byte, error) {
	header := make([]byte, 8)
	if _, err := io.ReadFull(r, header); err != nil {
		return 0, nil, err
	}
	op := binary.LittleEndian.Uint32(header[0:4])
	size := binary.LittleEndian.Uint32(header[4:8])
	if size > maxFrameSize {
		return 0, nil, errors.New("discordrpc: frame demasiado grande")
	}
	payload := make([]byte, int(size))
	if size > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, nil, err
		}
	}
	return op, payload, nil
}
