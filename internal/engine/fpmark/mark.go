// Package fpmark is the fingerprint of the 2.0 stream engine (owner
// decision K-224, issue #108): an invisible per-line mark in the video
// elementary stream, and the detector that reads it back.
//
// The mark is an SEI message of type user_data_unregistered (payloadType 5,
// ITU-T H.264 D.1.6 / H.265 D.2.6): a 16-byte UUID of our own followed by a
// signed record naming the server, the line, the channel and the time. The
// agent inserts it into every viewer's output (TS and HLS) of a channel whose
// fingerprint option is on, after the access unit delimiter of each keyframe
// and at least every few seconds; the picture is not touched and nothing is
// transcoded. A copy of the stream (`ffmpeg -c copy` into MPEG-TS, MP4, MKV,
// FLV, an HLS restream) keeps the SEI; a re-encode drops it.
//
// Signing: Main has one secret mark key per panel. Every stream server gets
// only its own key, derived from it (LBKey), and the record names the
// server, so the detector derives the key the record must be signed with.
// A stream server can therefore sign records only in its own name, and a
// restreamer without a key cannot make a valid record at all (a 96-bit
// HMAC-SHA256 tag). What a mark cannot prove: that the line did not hand its
// stream to someone else; it names the line whose stream it is.
package fpmark

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"hash"
	"time"
)

// UUID is the uuid_iso_iec_11578 of the mark's SEI message. It was chosen
// at random for IPTV OS, with no zero byte, so emulation prevention never
// changes it and a byte scan finds it in any container.
var UUID = [16]byte{0x6a, 0x9f, 0x2c, 0xd1, 0x4e, 0x83, 0x47, 0xb5, 0x9a, 0x16, 0xe2, 0x7c, 0x58, 0x3b, 0xf0, 0xa4}

// Version is the record layout written now.
const Version = 1

// Sizes of the record (after the UUID) and of the SEI payload.
const (
	RecordSize  = 1 + 4 + 8 + 8 + 4 + TagSize // version, lb, line, channel, unix seconds, tag
	TagSize     = 12
	PayloadSize = len(UUID) + RecordSize // 53: one byte of payloadSize
)

// Mark is what a record says: which server sent which line which channel
// when.
type Mark struct {
	LB      uint32
	Line    uint64
	Channel uint64
	Time    time.Time // whole seconds
}

// LBKey derives a stream server's signing key from the panel's mark key.
func LBKey(panelKey []byte, lb uint32) []byte {
	m := hmac.New(sha256.New, panelKey)
	m.Write([]byte("iptv-os fpmark lb key v1"))
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], lb)
	m.Write(b[:])
	return m.Sum(nil)
}

// PanelKey derives the panel's mark key from one of its long-lived secrets
// (the panel passes the seed of its token key: the mark key is then as old
// and as safe as that one, and nothing new has to be stored).
func PanelKey(secret []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("iptv-os fpmark panel key v1"))
	return m.Sum(nil)
}

// Signer writes signed records for one stream server. It is not safe for
// concurrent use (one per viewer, or a lock).
type Signer struct {
	lb  uint32
	mac hash.Hash
	sum []byte
}

// NewSigner returns a signer with the server's key (LBKey).
func NewSigner(lbKey []byte, lb uint32) *Signer {
	return &Signer{lb: lb, mac: hmac.New(sha256.New, lbKey), sum: make([]byte, 0, sha256.Size)}
}

// Record writes the signed record of line, channel and time at into dst
// (RecordSize bytes), in the signer's server's name.
func (s *Signer) Record(dst []byte, line, channel uint64, at time.Time) {
	_ = dst[RecordSize-1]
	dst[0] = Version
	binary.BigEndian.PutUint32(dst[1:5], s.lb)
	binary.BigEndian.PutUint64(dst[5:13], line)
	binary.BigEndian.PutUint64(dst[13:21], channel)
	binary.BigEndian.PutUint32(dst[21:25], uint32(at.Unix()))
	s.mac.Reset()
	s.mac.Write(UUID[:])
	s.mac.Write(dst[:25])
	s.sum = s.mac.Sum(s.sum[:0])
	copy(dst[25:RecordSize], s.sum[:TagSize])
}

// Parse reads a record (the bytes after the UUID, emulation prevention
// removed). ok is false for another version or a short record; the tag is
// not checked (Verify).
func Parse(rec []byte) (Mark, bool) {
	if len(rec) < RecordSize || rec[0] != Version {
		return Mark{}, false
	}
	return Mark{
		LB:      binary.BigEndian.Uint32(rec[1:5]),
		Line:    binary.BigEndian.Uint64(rec[5:13]),
		Channel: binary.BigEndian.Uint64(rec[13:21]),
		Time:    time.Unix(int64(binary.BigEndian.Uint32(rec[21:25])), 0).UTC(),
	}, true
}

// Verify checks a record's tag with the panel's mark key.
func Verify(panelKey, rec []byte) bool {
	if len(rec) < RecordSize || rec[0] != Version {
		return false
	}
	m := hmac.New(sha256.New, LBKey(panelKey, binary.BigEndian.Uint32(rec[1:5])))
	m.Write(UUID[:])
	m.Write(rec[:25])
	return subtle.ConstantTimeCompare(m.Sum(nil)[:TagSize], rec[25:RecordSize]) == 1
}
