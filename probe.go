package static

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

// probeFrame is the backend's answer to a probe join: {"t":"probe"}, or an
// err frame such as W6015 for another protocol.
type probeFrame struct {
	T     string            `json:"t"`
	Proto int               `json:"proto"`
	Build string            `json:"build"`
	D     map[string]string `json:"d"`
}

func (f probeFrame) protocolErr() bool { return f.T == "err" && f.D["code"] == "W6015" }

// probeJoin is the join a shell's runtime would send, asking for a probe
// frame instead of a session: no Mount runs.
func probeJoin(proto int, page string) []byte {
	b, _ := json.Marshal(map[string]any{"t": "join", "probe": true, "v": proto, "url": page})
	return b
}

// readSSEFrame reads the first data: event of an SSE body.
func readSSEFrame(r io.Reader) (probeFrame, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			var f probeFrame
			if err := json.Unmarshal([]byte(d), &f); err != nil {
				return probeFrame{}, fmt.Errorf("bad frame %q", d)
			}
			return f, nil
		}
	}
	if err := sc.Err(); err != nil {
		return probeFrame{}, err
	}
	return probeFrame{}, errors.New("no SSE frame")
}

// wsProbe sends a probe join on ws and reads the answer. The caller closes
// the connection.
func wsProbe(ws *websocket.Conn, proto int, page string, timeout time.Duration) (probeFrame, error) {
	if err := ws.SetDeadline(time.Now().Add(timeout)); err != nil {
		return probeFrame{}, err
	}
	if err := websocket.Message.Send(ws, string(probeJoin(proto, page))); err != nil {
		return probeFrame{}, err
	}
	var msg string
	if err := websocket.Message.Receive(ws, &msg); err != nil {
		return probeFrame{}, err
	}
	var f probeFrame
	if err := json.Unmarshal([]byte(msg), &f); err != nil {
		return probeFrame{}, fmt.Errorf("bad frame %q", msg)
	}
	return f, nil
}

// pipeListener is an in-memory net.Listener: the export's WebSocket probe
// reaches the app's handler without opening a port.
type pipeListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), done: make(chan struct{})}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr{} }

func (l *pipeListener) dial() (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.done:
		client.Close()
		server.Close()
		return nil, net.ErrClosed
	}
}

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }
