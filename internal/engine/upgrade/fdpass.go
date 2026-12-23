// Package upgrade hands a running agent's sockets to a new agent process:
// the listening sockets and open viewer connections travel as file
// descriptors over a Unix socket (SCM_RIGHTS) together with a JSON state, so
// the new process serves the same sockets without a viewer reconnecting.
//
// The old process starts the new one with one end of a socket pair as file
// descriptor 3 (environment IPTV_AGENT_HANDOVER=3). The exchange:
//
//	new → old  hello {proto, version, pid}       the new process loaded its config
//	old → new  files {kind, names/meta} + fds    listeners, then viewer connections (64 fds per frame)
//	old → new  state {raw JSON}                  what the new process needs to continue
//	old → new  done
//	new → old  ready                             the new process serves; the old one exits
//
// Until hello nothing has changed in the old process: a new process that
// does not say hello in time is killed and the old one goes on. After the
// old process committed (closed its listeners, handed its viewers) a new
// process that does not say ready in time is killed and the old process
// takes its listeners back (see Run).
package upgrade

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
)

// Proto is the version of the exchange. A new process refuses an old one
// with a higher version; fields are only ever added.
const Proto = 1

// MaxFDs is the most descriptors one frame carries.
const MaxFDs = 64

// maxFrame bounds one JSON frame (the state holds up to 20,000 HLS sessions).
const maxFrame = 64 << 20

// Conn is one end of the handover socket. Send and Recv may be used from one
// goroutine each.
type Conn struct {
	c      *net.UnixConn
	rm, wm sync.Mutex
}

// NewConn wraps a connected Unix stream socket.
func NewConn(c *net.UnixConn) *Conn { return &Conn{c: c} }

// Close closes the socket.
func (c *Conn) Close() error { return c.c.Close() }

// Send writes one frame: v as JSON and files as passed descriptors. The
// files stay open in the sender (the receiver gets its own copies).
func (c *Conn) Send(v any, files []*os.File) error {
	if len(files) > MaxFDs {
		return fmt.Errorf("upgrade: %d descriptors in one frame (at most %d)", len(files), MaxFDs)
	}
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(body) > maxFrame {
		return fmt.Errorf("upgrade: frame of %d bytes", len(body))
	}
	buf := make([]byte, 5, 5+len(body))
	binary.BigEndian.PutUint32(buf, uint32(len(body)))
	buf[4] = byte(len(files))
	buf = append(buf, body...)
	var oob []byte
	if len(files) > 0 {
		fds := make([]int, len(files))
		for i, f := range files {
			fds[i] = int(f.Fd())
		}
		oob = syscall.UnixRights(fds...)
	}
	c.wm.Lock()
	defer c.wm.Unlock()
	n, _, err := c.c.WriteMsgUnix(buf, oob, nil)
	if err != nil {
		return err
	}
	if n < len(buf) { // the descriptors went with the first bytes
		_, err = c.c.Write(buf[n:])
	}
	return err
}

// Recv reads one frame into v and returns the descriptors that came with it
// (the caller owns them).
func (c *Conn) Recv(v any) ([]*os.File, error) {
	c.rm.Lock()
	defer c.rm.Unlock()
	hdr := make([]byte, 5)
	oob := make([]byte, syscall.CmsgSpace(MaxFDs*4))
	n, oobn, flags, _, err := c.c.ReadMsgUnix(hdr, oob)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, io.EOF
	}
	files, perr := parseRights(oob[:oobn])
	closeAll := func() {
		for _, f := range files {
			f.Close()
		}
	}
	if perr != nil {
		closeAll()
		return nil, perr
	}
	if flags&syscall.MSG_CTRUNC != 0 {
		closeAll()
		return nil, errors.New("upgrade: descriptors truncated")
	}
	if n < len(hdr) {
		if _, err := io.ReadFull(c.c, hdr[n:]); err != nil {
			closeAll()
			return nil, err
		}
	}
	size := binary.BigEndian.Uint32(hdr)
	if int(hdr[4]) != len(files) || size > maxFrame {
		closeAll()
		return nil, fmt.Errorf("upgrade: frame announces %d descriptors and %d bytes, got %d descriptors", hdr[4], size, len(files))
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(c.c, body); err != nil {
		closeAll()
		return nil, err
	}
	if err := json.Unmarshal(body, v); err != nil {
		closeAll()
		return nil, err
	}
	return files, nil
}

func parseRights(oob []byte) ([]*os.File, error) {
	if len(oob) == 0 {
		return nil, nil
	}
	msgs, err := syscall.ParseSocketControlMessage(oob)
	if err != nil {
		return nil, err
	}
	var files []*os.File
	for _, m := range msgs {
		fds, err := syscall.ParseUnixRights(&m)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			syscall.CloseOnExec(fd)
			files = append(files, os.NewFile(uintptr(fd), "handover"))
		}
	}
	return files, nil
}

// Pair returns a connected pair of Unix stream sockets as files, both
// close-on-exec (os/exec clears that for the ExtraFiles it passes).
func Pair() (a, b *os.File, err error) {
	syscall.ForkLock.RLock() // no exec may inherit the pair before close-on-exec is set
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(fds[0])
		syscall.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, nil, err
	}
	return os.NewFile(uintptr(fds[0]), "handover-a"), os.NewFile(uintptr(fds[1]), "handover-b"), nil
}

// FileConn turns a socket file into a Conn; f is closed (the Conn holds its
// own descriptor).
func FileConn(f *os.File) (*Conn, error) {
	defer f.Close()
	nc, err := net.FileConn(f)
	if err != nil {
		return nil, err
	}
	uc, ok := nc.(*net.UnixConn)
	if !ok {
		nc.Close()
		return nil, errors.New("upgrade: not a Unix socket")
	}
	return NewConn(uc), nil
}

// File returns a duplicate descriptor of a TCP listener or connection
// (closing the original then leaves the socket open).
func File(v any) (*os.File, error) {
	type filer interface{ File() (*os.File, error) }
	if f, ok := v.(filer); ok {
		return f.File()
	}
	return nil, fmt.Errorf("upgrade: %T has no descriptor", v)
}
