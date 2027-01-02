package ingest

import (
	"fmt"
	"net"
	"os"
)

// At an update of the agent the ports stay open and go to the next process
// (Pause, Adopt): an encoder is cut off once, and when it connects again at
// once there is somebody to talk to. What it said before, its handshake and
// its place in the stream, stays behind. After an update that failed this
// process goes on with the ports itself (Resume).

// Port is an open port for the next process.
type Port struct {
	Proto string
	Addr  string // as it stands in the settings
	File  *os.File
}

func (s *Server) address(proto string) string {
	if proto == SRT {
		return s.cfg.SRTListen
	}
	return s.cfg.RTMPListen
}

// listen opens a protocol's port, or goes on with an open one; s.mu is held.
func (s *Server) listen(proto string) (listener, error) {
	f := s.ports[proto]
	delete(s.ports, proto)
	if f != nil {
		defer f.Close()
		if l, err := s.goOn(proto, f); err == nil {
			return l, nil
		}
	}
	if proto == SRT {
		return listenSRT(s, s.cfg.SRTListen)
	}
	return listenRTMP(s, s.cfg.RTMPListen)
}

func (s *Server) goOn(proto string, f *os.File) (listener, error) {
	if proto != SRT {
		ln, err := net.FileListener(f)
		if err != nil {
			return nil, err
		}
		return serveRTMP(s, ln), nil
	}
	c, err := net.FilePacketConn(f)
	if err != nil {
		return nil, err
	}
	pc, ok := c.(*net.UDPConn)
	if !ok {
		c.Close()
		return nil, fmt.Errorf("ingest: a %T is no port for SRT", c)
	}
	return serveSRT(s, pc), nil
}

// dropPorts closes the open ports nobody went on with; s.mu is held.
func (s *Server) dropPorts() {
	for _, f := range s.ports {
		f.Close()
	}
	s.ports = nil
}

// Pause cuts every encoder off and lets nobody in. The ports stay open: they
// are returned for the next process, which owns the files, and kept for
// Resume.
func (s *Server) Pause() (open []Port) {
	s.mu.Lock()
	s.paused = true
	var old []listener
	for _, proto := range []string{SRT, RTMP} {
		l := s.lis[proto]
		if l == nil {
			continue
		}
		old = append(old, l)
		delete(s.lis, proto)
		mine, err := l.file()
		if err != nil {
			continue // it is opened anew
		}
		if theirs, err := l.file(); err == nil {
			open = append(open, Port{Proto: proto, Addr: s.address(proto), File: theirs})
		}
		s.keep(proto, mine)
	}
	var pubs []*publisher
	for _, c := range s.byChan {
		if c.pub != nil {
			pubs = append(pubs, c.pub)
		}
	}
	s.mu.Unlock()
	for _, l := range old {
		l.close()
	}
	for _, p := range pubs {
		p.end()
	}
	return open
}

func (s *Server) keep(proto string, f *os.File) {
	if s.ports == nil {
		s.ports = map[string]*os.File{}
	}
	if old := s.ports[proto]; old != nil {
		old.Close()
	}
	s.ports[proto] = f
}

// Release closes the ports Pause kept: the next process opens them itself.
func (s *Server) Release() {
	s.mu.Lock()
	s.dropPorts()
	s.mu.Unlock()
}

// Resume undoes Pause.
func (s *Server) Resume() {
	s.mu.Lock()
	s.paused = false
	s.mu.Unlock()
	s.kick()
}

// Adopt takes an open port of the process before; the file is the server's
// from then on. It is used when a channel needs the protocol (Set) and the
// settings still name the same address.
func (s *Server) Adopt(proto, addr string, f *os.File) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || (proto != SRT && proto != RTMP) || addr != s.address(proto) {
		f.Close()
		return
	}
	s.keep(proto, f)
	s.kick()
}

// Settle: the channels are known; a port of the process before that none of
// them needs is closed.
func (s *Server) Settle() {
	s.mu.Lock()
	s.settled = true
	s.mu.Unlock()
	s.kick()
}
