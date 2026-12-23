package record

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
)

// Rec is one index record: one GOP of the recording, from a start point (PAT,
// PMT, keyframe) to the next one. Records of one chunk are contiguous in its
// TS file.
type Rec struct {
	Start   int64  // wall clock of the start point, unix ms
	Off     int64  // byte offset in the chunk's TS file
	Size    int64  // bytes
	Wall    int64  // ms: until the next start point, or until the last data before a hole
	Media   int64  // 90 kHz: duration by the key stream's DTS (0: not known)
	Seq     uint64 // HLS segment number: one or more GOPs share it; numbers left out before a GOP are the gap entries of a hole
	DiscSeq uint32 // discontinuities up to and including this record
	Flags   uint16
	Sum     uint32 // CRC-32C of the GOP's TS bytes
	Chunk   int64  // the chunk (its id); not stored, set when read
}

// Record flags.
const (
	FlagDisc     = 1 << 0 // a discontinuity before this GOP (recorder start, joint, hole)
	FlagSegStart = 1 << 1 // the first GOP of its HLS segment
	flagSeal     = 1 << 2 // not a GOP: the chunk was closed and synced (its data need not be checked again)
)

// End is the wall time after the record, unix ms.
func (r Rec) End() int64 { return r.Start + max(r.Wall, 1) }

// Disc reports a discontinuity before the record.
func (r Rec) Disc() bool { return r.Flags&FlagDisc != 0 }

// The index file: a header (magic, version), then fixed-size records.
const (
	idxMagic   = "IPTVRIDX"
	idxVersion = 2
	headerSize = 16
	// recSize is the size of one record on disk: start 8, off 8, size 4,
	// wall 4, media 4, seq 8, discseq 4, flags 2, pad 2, data CRC 4,
	// reserved 4, record CRC 4.
	recSize = 56
)

var (
	errBadRec    = errors.New("record: bad index record")
	errBadHeader = errors.New("record: not an index file of this version")
	castagnoli   = crc32.MakeTable(crc32.Castagnoli)
)

func indexHeader() []byte {
	b := make([]byte, headerSize)
	copy(b, idxMagic)
	binary.LittleEndian.PutUint16(b[8:], idxVersion)
	return b
}

func (r Rec) marshal(b []byte) {
	le := binary.LittleEndian
	le.PutUint64(b[0:], uint64(r.Start))
	le.PutUint64(b[8:], uint64(r.Off))
	le.PutUint32(b[16:], uint32(r.Size))
	le.PutUint32(b[20:], uint32(r.Wall))
	le.PutUint32(b[24:], uint32(r.Media))
	le.PutUint64(b[28:], r.Seq)
	le.PutUint32(b[36:], r.DiscSeq)
	le.PutUint16(b[40:], r.Flags)
	le.PutUint16(b[42:], 0)
	le.PutUint32(b[44:], r.Sum)
	le.PutUint32(b[48:], 0)
	le.PutUint32(b[52:], crc32.ChecksumIEEE(b[:52]))
}

func unmarshalRec(b []byte) (Rec, error) {
	le := binary.LittleEndian
	if le.Uint32(b[52:]) != crc32.ChecksumIEEE(b[:52]) {
		return Rec{}, errBadRec
	}
	return Rec{
		Start: int64(le.Uint64(b[0:])), Off: int64(le.Uint64(b[8:])), Size: int64(le.Uint32(b[16:])),
		Wall: int64(le.Uint32(b[20:])), Media: int64(le.Uint32(b[24:])), Seq: le.Uint64(b[28:]),
		DiscSeq: le.Uint32(b[36:]), Flags: le.Uint16(b[40:]), Sum: le.Uint32(b[44:]),
	}, nil
}

// idxState is what readIndex found besides the records.
type idxState struct {
	clean  bool // nothing after the valid records was dropped
	sealed bool // the last record is the seal: the chunk was closed and synced
}

// readIndex reads a chunk's index file. It returns the valid records: it
// stops at the first record that is torn, fails its checksum, is not
// contiguous with the one before, or lies beyond tsSize (when tsSize ≥ 0);
// a seal ends the records.
func readIndex(path string, chunk, tsSize int64) (recs []Rec, st idxState, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, st, err
	}
	if len(b) < headerSize || string(b[:8]) != idxMagic || binary.LittleEndian.Uint16(b[8:]) != idxVersion {
		return nil, st, nil
	}
	b = b[headerSize:]
	st.clean = len(b)%recSize == 0
	off := int64(0)
	for i := 0; i+recSize <= len(b); i += recSize {
		r, err := unmarshalRec(b[i : i+recSize])
		if err == nil && r.Flags&flagSeal != 0 && r.Off == off && r.Size == 0 {
			st.sealed = true
			st.clean = st.clean && i+recSize == len(b)
			return recs, st, nil
		}
		if err != nil || r.Off != off || r.Size <= 0 || r.Flags&flagSeal != 0 || (tsSize >= 0 && r.Off+r.Size > tsSize) ||
			(len(recs) > 0 && r.Seq < recs[len(recs)-1].Seq) {
			st.clean = false
			return recs, st, nil
		}
		r.Chunk = chunk
		recs = append(recs, r)
		off += r.Size
	}
	return recs, st, nil
}

// verifyData checks each record's data against its CRC; it returns how
// many records from the start are intact.
func verifyData(tsPath string, recs []Rec) (int, error) {
	f, err := os.Open(tsPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 1<<20)
	for i, r := range recs {
		h := crc32.New(castagnoli)
		if _, err := io.CopyN(h, br, r.Size); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return i, nil
			}
			return i, err
		}
		if h.Sum32() != r.Sum {
			return i, nil
		}
	}
	return len(recs), nil
}

// recoverChunk makes a chunk consistent after a crash: the index is cut
// after its last valid record and the TS file after that record's data (a
// GOP being written when the recorder stopped is dropped). A chunk that was
// not sealed (closed and synced) has its data checked against the records'
// CRCs, so data a power loss left zeroed or torn is cut as well; it is
// sealed afterwards. A chunk without a valid record is removed. It returns
// the records kept and what recovery knows about the numbers that may have
// been handed out for records it dropped.
func recoverChunk(tsPath, idxPath string, chunk int64) (recs []Rec, lost lostSeqs, err error) {
	st, err := os.Stat(tsPath)
	if err != nil {
		_ = os.Remove(idxPath)
		return nil, lostSeqs{unknown: true}, fmt.Errorf("record: chunk %d without its TS file: %w", chunk, err)
	}
	recs, is, err := readIndex(idxPath, chunk, st.Size())
	if err != nil {
		_ = os.Remove(tsPath)
		return nil, lostSeqs{unknown: true}, fmt.Errorf("record: chunk %d without its index: %w", chunk, err)
	}
	// an index record is one write: a torn or damaged one is not a crash of
	// the process but of the machine (or the disk); then records may be
	// missing whose numbers are not known
	lost.unknown = !is.clean
	if !is.sealed && len(recs) > 0 {
		n, err := verifyData(tsPath, recs)
		if err != nil {
			return nil, lostSeqs{unknown: true}, fmt.Errorf("record: chunk %d: checking its data: %w", chunk, err)
		}
		if n < len(recs) { // data lost: a power loss, newer records may be gone too
			lost.max, lost.known, lost.unknown = recs[len(recs)-1].Seq, true, true
			recs, is.clean = recs[:n], false
		}
	}
	if len(recs) == 0 {
		_ = os.Remove(tsPath)
		_ = os.Remove(idxPath)
		return nil, lost, nil
	}
	last := recs[len(recs)-1]
	if !is.clean {
		if err := os.Truncate(idxPath, headerSize+int64(len(recs))*recSize); err != nil {
			return nil, lost, err
		}
	}
	if end := last.Off + last.Size; st.Size() != end { // the GOP being written: it had no number yet
		if err := os.Truncate(tsPath, end); err != nil {
			return nil, lost, err
		}
	}
	if !is.sealed || !is.clean {
		if err := sealIndex(tsPath, idxPath, last.Off+last.Size); err != nil {
			return nil, lost, err
		}
	}
	return recs, lost, nil
}

// lostSeqs is what recovery knows about dropped records' segment numbers.
type lostSeqs struct {
	max     uint64 // the highest number of a dropped record that could be read
	known   bool   // max is set
	unknown bool   // records may have been dropped whose numbers are not known
}

func (l *lostSeqs) add(o lostSeqs) {
	if o.known && (!l.known || o.max > l.max) {
		l.max, l.known = o.max, true
	}
	l.unknown = l.unknown || o.unknown
}

// sealIndex syncs a chunk that is checked (or closed) and appends the seal.
func sealIndex(tsPath, idxPath string, end int64) error {
	tf, err := os.OpenFile(tsPath, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	err = tf.Sync()
	tf.Close()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(idxPath, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Sync(); err != nil {
		return err
	}
	if err := appendRec(f, sealRec(end)); err != nil {
		return err
	}
	return f.Sync()
}

func sealRec(end int64) Rec { return Rec{Off: end, Flags: flagSeal} }

// appendRec writes one record to an index file opened for appending.
func appendRec(w io.Writer, r Rec) error {
	var b [recSize]byte
	r.marshal(b[:])
	_, err := w.Write(b[:])
	return err
}
