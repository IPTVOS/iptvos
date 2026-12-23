// Package xuiimport reads the database backup of an XUI.one panel and plans
// its migration into IPTV OS.
//
// The backup is a mysqldump / mariadb-dump file (plain or gzip). It is read,
// never executed: a small streaming parser picks the CREATE TABLE and INSERT
// statements apart and hands over the rows of the tables asked for. Rows of
// the other tables (logs, statistics …) are only counted, so memory follows
// what is kept, not the size of the file.
package xuiimport

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// Limits that keep a damaged or hostile file from exhausting memory.
const (
	maxStatement = 4 << 20  // a CREATE TABLE or a skipped statement other than INSERT
	maxValue     = 64 << 20 // one field (a long plot, a JSON list of 100 000 bouquet ids)
	maxColumns   = 1024
	maxIdent     = 256
	// MaxKept caps the bytes of all kept values together: the rows the
	// importer holds in memory (a gzip may expand far beyond its upload size).
	MaxKept = int64(2) << 30
)

// ErrTooLarge: the tables the importer reads hold more than MaxKept bytes.
var ErrTooLarge = errors.New("the tables to import are larger than the importer reads at once (2 GB)")

// ErrNotDump: the file does not look like a MySQL / MariaDB dump.
var ErrNotDump = errors.New("not a MySQL / MariaDB dump")

// Value is one field: its text as written in the dump (numbers too), or NULL.
type Value struct {
	S    string
	Null bool
}

// Table is what a dump says about one table.
type Table struct {
	Name    string
	Columns []string // as in CREATE TABLE
	Rows    int64    // rows in its INSERT statements (kept or not)
}

// Want says which columns of a table to keep: nil = the table's rows are only
// counted. A wanted column the table does not have comes as NULL.
type Want func(table string, columns []string) []string

// Dump is the result of reading a dump.
type Dump struct {
	Tables map[string]*Table
	Order  []string // table names in the order the dump declares them
}

// RowFunc receives a kept row: values in the order Want asked for.
type RowFunc func(table string, row []Value) error

// Read parses a dump (plain or gzip) from r. want picks the tables and
// columns; row gets each kept row as it is read.
func Read(r io.Reader, want Want, row RowFunc) (*Dump, error) {
	br := bufio.NewReaderSize(r, 1<<20)
	if magic, err := br.Peek(2); err == nil && magic[0] == 0x1f && magic[1] == 0x8b {
		zr, err := gzip.NewReader(br)
		if err != nil {
			return nil, fmt.Errorf("gzip: %w", err)
		}
		defer zr.Close()
		br = bufio.NewReaderSize(zr, 1<<20)
	}
	if bom, err := br.Peek(3); err == nil && bom[0] == 0xef && bom[1] == 0xbb && bom[2] == 0xbf {
		_, _ = br.Discard(3) // saved by a Windows editor
	}
	p := &parser{r: br, want: want, row: row, d: &Dump{Tables: map[string]*Table{}}, keep: map[string][]int{}, delim: ";"}
	if err := p.run(); err != nil {
		return nil, err
	}
	if len(p.d.Tables) == 0 {
		return nil, ErrNotDump
	}
	return p.d, nil
}

type parser struct {
	r     *bufio.Reader
	want  Want
	row   RowFunc
	d     *Dump
	keep  map[string][]int // table → for each wanted column its index in the table (-1 missing); absent = not kept
	line  int
	delim string // statement delimiter (DELIMITER ;; around stored routines)
	kept  int64  // bytes of kept values so far (MaxKept)
}

func (p *parser) errorf(format string, a ...any) error {
	return fmt.Errorf("line %d: %s", p.line+1, fmt.Sprintf(format, a...))
}

func (p *parser) next() (byte, error) {
	c, err := p.r.ReadByte()
	if c == '\n' {
		p.line++
	}
	return c, err
}

func (p *parser) peek() (byte, error) {
	b, err := p.r.Peek(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (p *parser) back() {
	_ = p.r.UnreadByte()
	if b, err := p.r.Peek(1); err == nil && b[0] == '\n' {
		p.line--
	}
}

// skipSpace skips white space and comments between statements and tokens.
func (p *parser) skipSpace() error {
	for {
		two, err := p.r.Peek(2)
		if len(two) == 0 {
			return err
		}
		c := two[0]
		pair := len(two) == 2 && (c == '-' && two[1] == '-' || c == '/' && two[1] == '*')
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			_, _ = p.next()
		case c == '#' || pair && c == '-':
			if err := p.skipLine(); err != nil {
				return err
			}
		case pair && c == '/':
			_, _ = p.next()
			_, _ = p.next()
			if err := p.skipBlockComment(); err != nil {
				return err
			}
		default:
			return nil
		}
	}
}

func (p *parser) skipLine() error {
	for {
		c, err := p.next()
		if err != nil || c == '\n' {
			return err
		}
	}
}

// skipBlockComment skips to the end of /* … */ (also mysqldump's
// version comments /*!40101 SET … */: session settings, nothing to keep).
func (p *parser) skipBlockComment() error {
	prev := byte(0)
	for {
		c, err := p.next()
		if err != nil {
			return p.errorf("unterminated comment")
		}
		if prev == '*' && c == '/' {
			return nil
		}
		prev = c
	}
}

// word reads a bare keyword or identifier (letters, digits, _ and $).
func (p *parser) word() (string, error) {
	var b strings.Builder
	for {
		c, err := p.next()
		if err != nil {
			if b.Len() > 0 && err == io.EOF {
				return b.String(), nil
			}
			return b.String(), err
		}
		if c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			if b.Len() >= maxIdent {
				return "", p.errorf("identifier too long")
			}
			b.WriteByte(c)
			continue
		}
		p.back()
		return b.String(), nil
	}
}

// ident reads `quoted` or bare identifier.
func (p *parser) ident() (string, error) {
	if err := p.skipSpace(); err != nil {
		return "", err
	}
	c, err := p.peek()
	if err != nil {
		return "", err
	}
	if c != '`' {
		return p.word()
	}
	_, _ = p.next()
	var b strings.Builder
	for {
		c, err := p.next()
		if err != nil {
			return "", p.errorf("unterminated identifier")
		}
		if c == '`' {
			if n, _ := p.peek(); n == '`' {
				_, _ = p.next()
				b.WriteByte('`')
				continue
			}
			return b.String(), nil
		}
		if b.Len() >= maxIdent {
			return "", p.errorf("identifier too long")
		}
		b.WriteByte(c)
	}
}

func (p *parser) run() error {
	for {
		if err := p.skipSpace(); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		kw, err := p.word()
		if err != nil && err != io.EOF {
			return err
		}
		switch strings.ToUpper(kw) {
		case "CREATE":
			err = p.create()
		case "INSERT", "REPLACE":
			err = p.insert()
		case "DELIMITER":
			err = p.delimiter()
		case "":
			c, _ := p.next()
			if c == ';' {
				continue
			}
			if len(p.d.Tables) == 0 {
				return ErrNotDump
			}
			return p.errorf("unexpected %q", c)
		default:
			if len(p.d.Tables) == 0 && !knownStatement(kw) {
				return ErrNotDump
			}
			_, err = p.statement(false)
		}
		if err != nil {
			if err == io.EOF {
				return p.errorf("the file ends in the middle of a statement (incomplete backup?)")
			}
			return err
		}
	}
}

// delimiter reads "DELIMITER ;;": the rest of the line is the new delimiter.
func (p *parser) delimiter() error {
	var b strings.Builder
	for {
		c, err := p.next()
		if err != nil && err != io.EOF {
			return err
		}
		if err == io.EOF || c == '\n' {
			break
		}
		b.WriteByte(c)
	}
	d := strings.TrimSpace(b.String())
	if d == "" || len(d) > 8 {
		return p.errorf("bad DELIMITER")
	}
	p.delim = d
	return nil
}

// knownStatement: statements a dump has before its first table.
func knownStatement(kw string) bool {
	switch strings.ToUpper(kw) {
	case "SET", "DROP", "USE", "LOCK", "UNLOCK", "ALTER", "DELIMITER", "START", "COMMIT", "BEGIN":
		return true
	}
	return false
}

// statement reads the rest of a statement up to its ";" (quotes respected).
// keep: return the text (at most maxStatement); else it is only skipped.
func (p *parser) statement(keep bool) (string, error) {
	var b bytes.Buffer
	var quote byte
	var tail []byte // the last bytes outside quotes, to find a delimiter longer than one byte
	for {
		c, err := p.next()
		if err != nil {
			return "", err
		}
		if keep {
			if b.Len() >= maxStatement {
				return "", p.errorf("statement too long")
			}
			b.WriteByte(c)
		}
		switch {
		case quote != 0:
			if c == '\\' && quote != '`' {
				n, err := p.next()
				if err != nil {
					return "", err
				}
				if keep {
					b.WriteByte(n)
				}
			} else if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"' || c == '`':
			quote = c
			tail = tail[:0]
		default:
			tail = append(tail, c)
			if len(tail) > len(p.delim) {
				tail = tail[len(tail)-len(p.delim):]
			}
			if string(tail) == p.delim {
				s := b.String()
				if keep {
					s = s[:len(s)-len(p.delim)]
				}
				return s, nil
			}
		}
	}
}

// create handles CREATE TABLE; other CREATE statements (views, triggers) are skipped.
func (p *parser) create() error {
	text, err := p.statement(true)
	if err != nil {
		return err
	}
	name, cols, ok, err := parseCreateTable(text)
	if err != nil {
		return p.errorf("%v", err)
	}
	if !ok {
		return nil
	}
	t := &Table{Name: name, Columns: cols}
	if _, dup := p.d.Tables[name]; !dup {
		p.d.Order = append(p.d.Order, name)
	}
	p.d.Tables[name] = t
	delete(p.keep, name)
	if p.want != nil {
		if want := p.want(name, cols); want != nil {
			idx := make([]int, len(want))
			for i, w := range want {
				idx[i] = indexOf(cols, w)
			}
			p.keep[name] = idx
		}
	}
	return nil
}

func indexOf(list []string, s string) int {
	for i, x := range list {
		if x == s {
			return i
		}
	}
	return -1
}

// parseCreateTable: the table name and column names of "TABLE [IF NOT EXISTS] `t` ( … ) …".
func parseCreateTable(text string) (name string, cols []string, ok bool, err error) {
	s := strings.TrimSpace(text)
	for _, w := range []string{"TEMPORARY"} {
		if hasPrefixFold(s, w) {
			s = strings.TrimSpace(s[len(w):])
		}
	}
	if !hasPrefixFold(s, "TABLE") {
		return "", nil, false, nil
	}
	s = strings.TrimSpace(s[len("TABLE"):])
	if hasPrefixFold(s, "IF NOT EXISTS") {
		s = strings.TrimSpace(s[len("IF NOT EXISTS"):])
	}
	name, rest, err := cutIdent(s)
	if err != nil {
		return "", nil, false, err
	}
	open := strings.IndexByte(rest, '(')
	if open < 0 {
		return "", nil, false, fmt.Errorf("CREATE TABLE %s: no column list", name)
	}
	for _, item := range splitTop(rest[open+1:]) {
		item = strings.TrimSpace(item)
		if item == "" || item[0] != '`' {
			continue // PRIMARY KEY, KEY, UNIQUE, CONSTRAINT, FULLTEXT …
		}
		col, _, err := cutIdent(item)
		if err != nil {
			return "", nil, false, err
		}
		if len(cols) >= maxColumns {
			return "", nil, false, fmt.Errorf("CREATE TABLE %s: too many columns", name)
		}
		cols = append(cols, col)
	}
	if len(cols) == 0 {
		return "", nil, false, fmt.Errorf("CREATE TABLE %s: no columns", name)
	}
	return name, cols, true, nil
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// cutIdent takes a `quoted` or bare identifier off the front of s.
func cutIdent(s string) (string, string, error) {
	if s == "" {
		return "", "", errors.New("identifier expected")
	}
	if s[0] == '`' {
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			if s[i] == '`' {
				if i+1 < len(s) && s[i+1] == '`' {
					b.WriteByte('`')
					i++
					continue
				}
				return b.String(), s[i+1:], nil
			}
			b.WriteByte(s[i])
		}
		return "", "", errors.New("unterminated identifier")
	}
	i := 0
	for i < len(s) && (s[i] == '_' || s[i] == '$' || s[i] >= '0' && s[i] <= '9' || s[i]|0x20 >= 'a' && s[i]|0x20 <= 'z') {
		i++
	}
	if i == 0 {
		return "", "", errors.New("identifier expected")
	}
	return s[:i], s[i:], nil
}

// splitTop splits the body of a column list at top-level commas, up to the
// list's closing parenthesis (quotes and nested parentheses respected).
func splitTop(s string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote != '`' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return append(out, s[start:i])
			}
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// insert handles INSERT [IGNORE] INTO `t` [(cols)] VALUES (…),(…);
func (p *parser) insert() error {
	name, err := p.ident()
	if err != nil {
		return err
	}
	for strings.EqualFold(name, "IGNORE") || strings.EqualFold(name, "LOW_PRIORITY") || strings.EqualFold(name, "DELAYED") || strings.EqualFold(name, "HIGH_PRIORITY") {
		if name, err = p.ident(); err != nil {
			return err
		}
	}
	if strings.EqualFold(name, "INTO") {
		if name, err = p.ident(); err != nil {
			return err
		}
	}
	t := p.d.Tables[name]
	if t == nil {
		return p.errorf("INSERT into %q before its CREATE TABLE (the backup must include the table structure: mysqldump without --no-create-info)", name)
	}
	idx, kept := p.keep[name]
	// an explicit column list re-maps the wanted columns onto the row's positions
	if err := p.skipSpace(); err != nil {
		return err
	}
	if c, _ := p.peek(); c == '(' {
		_, _ = p.next()
		var listed []string
		for {
			col, err := p.ident()
			if err != nil {
				return err
			}
			listed = append(listed, col)
			if err := p.skipSpace(); err != nil {
				return err
			}
			c, err := p.next()
			if err != nil {
				return err
			}
			if c == ')' {
				break
			}
			if c != ',' || len(listed) > maxColumns {
				return p.errorf("bad column list in INSERT into %q", name)
			}
		}
		if kept {
			re := make([]int, len(idx))
			for i, ti := range idx {
				re[i] = -1
				if ti >= 0 {
					re[i] = indexOf(listed, t.Columns[ti])
				}
			}
			idx = re
		}
	}
	kw, err := p.ident()
	if err != nil {
		return err
	}
	if !strings.EqualFold(kw, "VALUES") && !strings.EqualFold(kw, "VALUE") {
		return p.errorf("INSERT into %q: VALUES expected", name)
	}
	// the row positions that are wanted: only their values are kept
	var need []bool
	for _, ti := range idx {
		if ti >= 0 {
			for len(need) <= ti {
				need = append(need, false)
			}
			need[ti] = true
		}
	}
	var vals []Value
	for {
		if err := p.skipSpace(); err != nil {
			return err
		}
		c, err := p.next()
		if err != nil {
			return err
		}
		if c != '(' {
			return p.errorf("INSERT into %q: ( expected", name)
		}
		vals, err = p.tuple(vals[:0], kept, need)
		if err != nil {
			return err
		}
		t.Rows++
		if kept && p.row != nil {
			row := make([]Value, len(idx))
			for i, ti := range idx {
				if ti >= 0 && ti < len(vals) {
					row[i] = vals[ti]
				} else {
					row[i] = Value{Null: true}
				}
			}
			if err := p.row(name, row); err != nil {
				return err
			}
		}
		if err := p.skipSpace(); err != nil {
			return err
		}
		c, err = p.next()
		if err != nil {
			return err
		}
		if c == ';' {
			return nil
		}
		if c != ',' {
			// ON DUPLICATE KEY UPDATE … : not written by mysqldump; skip the rest
			p.back()
			_, err := p.statement(false)
			return err
		}
	}
}

// tuple reads the values of one row after its "(" up to and including ")".
// keep false: values are scanned but not stored.
func (p *parser) tuple(vals []Value, keep bool, need []bool) ([]Value, error) {
	for {
		if err := p.skipSpace(); err != nil {
			return nil, err
		}
		pos := len(vals)
		want := keep && pos < len(need) && need[pos]
		v, err := p.value(want)
		if err != nil {
			return nil, err
		}
		if want {
			if p.kept += int64(len(v.S)); p.kept > MaxKept {
				return nil, ErrTooLarge
			}
		}
		if keep {
			if len(vals) >= maxColumns {
				return nil, p.errorf("too many values in a row")
			}
			vals = append(vals, v)
		}
		if err := p.skipSpace(); err != nil {
			return nil, err
		}
		c, err := p.next()
		if err != nil {
			return nil, err
		}
		if c == ')' {
			return vals, nil
		}
		if c != ',' {
			return nil, p.errorf("unexpected %q in a row", c)
		}
	}
}

// value reads one literal: 'string', NULL, a number, 0x… hex, _charset'…', b'…'.
func (p *parser) value(keep bool) (Value, error) {
	c, err := p.peek()
	if err != nil {
		return Value{}, err
	}
	switch {
	case c == '\'' || c == '"':
		_, _ = p.next()
		s, err := p.quoted(c, keep)
		return Value{S: s}, err
	case c == '_' || c|0x20 == 'b' || c|0x20 == 'x' || c|0x20 == 'n':
		w, err := p.word()
		if err != nil {
			return Value{}, err
		}
		if strings.EqualFold(w, "NULL") {
			return Value{Null: true}, nil
		}
		if n, _ := p.peek(); n == '\'' { // _utf8mb4'…', _binary'…', b'0101', x'4142'
			_, _ = p.next()
			s, err := p.quoted('\'', keep)
			if err != nil {
				return Value{}, err
			}
			if strings.EqualFold(w, "x") && keep {
				if b, err := hex.DecodeString(s); err == nil {
					s = text(b)
				}
			}
			return Value{S: s}, nil
		}
		if w[0] == '_' { // _binary 'abc' (with a space)
			if err := p.skipSpace(); err != nil {
				return Value{}, err
			}
			if n, _ := p.peek(); n == '\'' {
				_, _ = p.next()
				s, err := p.quoted('\'', keep)
				return Value{S: s}, err
			}
		}
		return Value{S: w}, nil
	default:
		return p.bare(keep)
	}
}

// bare reads an unquoted literal (number, 0x hex, true/false) up to , or ).
func (p *parser) bare(keep bool) (Value, error) {
	var b strings.Builder
	n := 0
	for {
		c, err := p.peek()
		if err != nil {
			return Value{}, err
		}
		if c == ',' || c == ')' || c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			break
		}
		_, _ = p.next()
		n++
		if keep { // a skipped value (a --hex-blob log row) may be any length
			if b.Len() >= maxValue {
				return Value{}, p.errorf("value too long")
			}
			b.WriteByte(c)
		}
	}
	s := b.String()
	if n == 0 {
		return Value{}, p.errorf("value expected")
	}
	if keep && len(s) > 2 && s[0] == '0' && s[1]|0x20 == 'x' {
		if raw, err := hex.DecodeString(s[2:]); err == nil {
			s = text(raw)
		}
	}
	return Value{S: s}, nil
}

// quoted reads a string literal after its opening quote: backslash escapes
// and doubled quotes as MySQL writes them.
func (p *parser) quoted(q byte, keep bool) (string, error) {
	var b bytes.Buffer
	for {
		c, err := p.next()
		if err != nil {
			return "", p.errorf("unterminated string")
		}
		if c == q {
			if n, _ := p.peek(); n == q {
				_, _ = p.next()
			} else {
				return text(b.Bytes()), nil
			}
		} else if c == '\\' {
			n, err := p.next()
			if err != nil {
				return "", p.errorf("unterminated string")
			}
			switch n {
			case '0':
				c = 0
			case 'b':
				c = '\b'
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			case 'Z':
				c = 0x1a
			case '%', '_':
				if keep {
					b.WriteByte('\\')
				}
				c = n
			default:
				c = n
			}
		}
		if keep {
			if b.Len() >= maxValue {
				return "", p.errorf("value too long")
			}
			b.WriteByte(c)
		}
	}
}

// text turns dump bytes into a string; invalid UTF-8 (a latin1 table) is replaced.
func text(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}
