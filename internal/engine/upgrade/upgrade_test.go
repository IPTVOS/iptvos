package upgrade

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const modeEnv = "UPGRADE_TEST_MODE"

// TestMain doubles as the new process: with modeEnv set the test binary
// plays the child side.
func TestMain(m *testing.M) {
	if mode := os.Getenv(modeEnv); mode != "" {
		os.Exit(child(mode))
	}
	os.Exit(m.Run())
}

func child(mode string) int {
	c, err := FromEnv()
	if err != nil || c == nil {
		fmt.Fprintln(os.Stderr, "child: no handover socket", err)
		return 3
	}
	switch mode {
	case "exit":
		return 1
	case "hang":
		time.Sleep(time.Minute)
		return 1
	}
	if err := c.Hello("child-1", "one", "two"); err != nil {
		return 4
	}
	h, err := c.Receive(10 * time.Second)
	if err != nil {
		fmt.Fprintln(os.Stderr, "child: receive", err)
		return 5
	}
	if mode == "abort" {
		c.Abort(errors.New("test abort"))
		return 1
	}
	l := h.Listener("main")
	if l == nil {
		return 6
	}
	ln, err := net.FileListener(l.File)
	if err != nil {
		return 7
	}
	for _, hc := range h.Conns {
		var meta struct{ Name string }
		_ = json.Unmarshal(hc.Meta, &meta)
		nc, err := net.FileConn(hc.File)
		if err != nil {
			return 8
		}
		fmt.Fprintf(nc, "child continues %s\n", meta.Name)
		defer nc.Close()
	}
	var state struct{ N int }
	_ = json.Unmarshal(h.State, &state)
	if err := c.Ready(); err != nil {
		return 9
	}
	if mode == "leave" {
		return 7
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ln.(*net.TCPListener).SetDeadline(time.Now().Add(200 * time.Millisecond))
		nc, err := ln.Accept()
		if err != nil {
			continue
		}
		fmt.Fprintf(nc, "served by the new process, state %d\n", state.N)
		nc.Close()
	}
	return 0
}

type rig struct {
	ln     net.Listener
	client net.Conn // the viewer's end
	server net.Conn // the old process's end
}

func newRig(t *testing.T) *rig {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cl, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	sv, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close(); cl.Close(); sv.Close() })
	return &rig{ln: ln, client: cl, server: sv}
}

func (r *rig) commit(committed *atomic.Bool) func() (*Handoff, error) {
	return func() (*Handoff, error) {
		committed.Store(true)
		lf, err := File(r.ln)
		if err != nil {
			return nil, err
		}
		cf, err := File(r.server)
		if err != nil {
			return nil, err
		}
		r.ln.Close() // the socket stays open through the copies
		r.server.Close()
		return &Handoff{Listeners: []Listener{{Name: "main", Addr: "test", File: lf}},
			Conns: []HandedConn{{Meta: json.RawMessage(`{"Name":"viewer-1"}`), File: cf}},
			State: json.RawMessage(`{"N":42}`)}, nil
	}
}

func opts(mode string) Options {
	return Options{Binary: os.Args[0], Args: []string{"-test.run=^$"}, Env: append(os.Environ(), modeEnv+"="+mode),
		PrepareTimeout: 3 * time.Second, ReadyTimeout: 3 * time.Second}
}

func TestHandoverListenerAndConnection(t *testing.T) {
	r := newRig(t)
	addr := r.ln.Addr().String()
	var committed atomic.Bool
	res, err := Run(context.Background(), opts("ok"), nil, r.commit(&committed), func(*Handoff) { t.Error("rollback") })
	if err != nil {
		t.Fatal(err)
	}
	if res.Version != "child-1" || res.PID == os.Getpid() {
		t.Fatalf("result %+v", res)
	}
	// the viewer's connection goes on, written by the new process
	r.client.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(r.client).ReadString('\n')
	if err != nil || line != "child continues viewer-1\n" {
		t.Fatalf("handed connection: %q %v", line, err)
	}
	// the listening socket is the same: a new connection reaches the new process
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	b, _ := io.ReadAll(c)
	if !strings.Contains(string(b), "served by the new process, state 42") {
		t.Fatalf("listener: %q", b)
	}
}

func TestNoHelloNothingChanges(t *testing.T) {
	for _, mode := range []string{"exit", "hang"} {
		t.Run(mode, func(t *testing.T) {
			r := newRig(t)
			var committed atomic.Bool
			o := opts(mode)
			o.PrepareTimeout = 500 * time.Millisecond
			_, err := Run(context.Background(), o, nil, r.commit(&committed), func(*Handoff) { t.Error("rollback") })
			if err == nil || errors.Is(err, ErrRolledBack) {
				t.Fatalf("err %v", err)
			}
			if committed.Load() {
				t.Fatal("committed without a hello")
			}
			// the old process still owns its sockets
			fmt.Fprintf(r.server, "still here\n")
			r.client.SetReadDeadline(time.Now().Add(time.Second))
			if line, _ := bufio.NewReader(r.client).ReadString('\n'); line != "still here\n" {
				t.Fatalf("connection: %q", line)
			}
		})
	}
}

func TestRefusedByCheck(t *testing.T) {
	r := newRig(t)
	var committed atomic.Bool
	_, err := Run(context.Background(), opts("ok"), func(h Hello) error { return fmt.Errorf("version %s refused", h.Version) },
		r.commit(&committed), func(*Handoff) { t.Error("rollback") })
	if err == nil || committed.Load() {
		t.Fatalf("err %v committed %v", err, committed.Load())
	}
}

func TestRollbackAfterCommit(t *testing.T) {
	r := newRig(t)
	addr := r.ln.Addr().String()
	var committed atomic.Bool
	var back *Handoff
	_, err := Run(context.Background(), opts("abort"), nil, r.commit(&committed), func(h *Handoff) { back = h })
	if !errors.Is(err, ErrRolledBack) || back == nil {
		t.Fatalf("err %v handoff %v", err, back)
	}
	defer back.Close()
	// the old process takes its listener back from the copy it kept
	ln, err := net.FileListener(back.Listener("main").File)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			io.WriteString(c, "old again\n")
			c.Close()
		}
	}()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if b, _ := io.ReadAll(c); string(b) != "old again\n" {
		t.Fatalf("after rollback: %q", b)
	}
}

// TestNewProcessIsNotReaped: when the new process dies while the old one
// still runs, its exit status stays for the service manager, which gets it
// when the old process ends too.
func TestNewProcessIsNotReaped(t *testing.T) {
	r := newRig(t)
	var committed atomic.Bool
	check := func(h Hello) error {
		if !h.Can("two") || h.Can("three") {
			return fmt.Errorf("capabilities %v", h.Caps)
		}
		return nil
	}
	res, err := Run(context.Background(), opts("leave"), check, r.commit(&committed), func(*Handoff) { t.Error("rollback") })
	if err != nil {
		t.Fatal(err)
	}
	r.client.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadAll(r.client); err != nil { // it is gone with its copy of the connection
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	var st syscall.WaitStatus
	if pid, err := syscall.Wait4(res.PID, &st, 0, nil); err != nil || pid != res.PID || st.ExitStatus() != 7 {
		t.Fatalf("its status was taken: pid %d status %d, %v", pid, st.ExitStatus(), err)
	}
}

func TestManyDescriptorsInFrames(t *testing.T) {
	a, b, err := Pair()
	if err != nil {
		t.Fatal(err)
	}
	ca, err := FileConn(a)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := FileConn(b)
	if err != nil {
		t.Fatal(err)
	}
	defer ca.Close()
	defer cb.Close()
	h := &Handoff{State: json.RawMessage(`{"big":"` + strings.Repeat("x", 1<<20) + `"}`)}
	for i := 0; i < 150; i++ {
		f, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		h.Conns = append(h.Conns, HandedConn{Meta: json.RawMessage(fmt.Sprintf(`{"i":%d}`, i)), File: f})
	}
	defer h.Close()
	errc := make(chan error, 1)
	go func() { errc <- send(ca, h) }()
	got, err := (&Child{c: cb}).Receive(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	if len(got.Conns) != 150 || len(got.State) != len(h.State) {
		t.Fatalf("conns %d state %d", len(got.Conns), len(got.State))
	}
	for i, c := range got.Conns {
		if string(c.Meta) != fmt.Sprintf(`{"i":%d}`, i) || c.File == nil {
			t.Fatalf("conn %d: %s", i, c.Meta)
		}
	}
}
