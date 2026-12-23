package xuiimport

import (
	"bytes"
	"compress/gzip"
	"errors"
	"strings"
	"testing"
)

const tinyDump = "-- MySQL dump 10.19  Distrib 10.3.39-MariaDB\n" +
	"/*!40101 SET NAMES utf8mb4 */;\n" +
	"DROP TABLE IF EXISTS `t`;\n" +
	"CREATE TABLE `t` (\n" +
	"  `id` int(11) NOT NULL AUTO_INCREMENT,\n" +
	"  `name` varchar(255) DEFAULT 'a,b' COMMENT 'x (y)',\n" +
	"  `kind` enum('a','b') DEFAULT NULL,\n" +
	"  `n` float DEFAULT 0,\n" +
	"  PRIMARY KEY (`id`),\n" +
	"  KEY `k` (`name`(10),`kind`)\n" +
	") ENGINE=InnoDB DEFAULT CHARSET=utf8;\n" +
	"LOCK TABLES `t` WRITE;\n" +
	"/*!40000 ALTER TABLE `t` DISABLE KEYS */;\n" +
	"INSERT INTO `t` VALUES (1,'it\\'s \\\"x\\\"\\n;(),','a',-1.5),(2,NULL,'b',0x41),(3,'dbl''q',_binary 'z',1e3);\n" +
	"INSERT INTO `t` (`kind`,`id`) VALUES ('b',4);\n" +
	"UNLOCK TABLES;\n" +
	"CREATE TABLE `logs` (`id` int, `msg` text);\n" +
	"INSERT INTO `logs` VALUES (1,'one;two'),(2,'three\\\\'),(3,'');\n" +
	"/*!50003 CREATE TRIGGER x */;\n"

func readAll(t *testing.T, dump []byte, want Want) (*Dump, map[string][][]Value) {
	t.Helper()
	rows := map[string][][]Value{}
	d, err := Read(bytes.NewReader(dump), want, func(table string, row []Value) error {
		rows[table] = append(rows[table], row)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return d, rows
}

func TestReadDump(t *testing.T) {
	want := func(table string, cols []string) []string {
		if table == "t" {
			return []string{"name", "id", "missing", "n"}
		}
		return nil
	}
	for _, gz := range []bool{false, true} {
		data := []byte(tinyDump)
		if gz {
			var b bytes.Buffer
			w := gzip.NewWriter(&b)
			_, _ = w.Write(data)
			_ = w.Close()
			data = b.Bytes()
		}
		d, rows := readAll(t, data, want)
		if got := strings.Join(d.Order, ","); got != "t,logs" {
			t.Fatalf("tables %q", got)
		}
		if got := strings.Join(d.Tables["t"].Columns, ","); got != "id,name,kind,n" {
			t.Fatalf("columns %q", got)
		}
		if d.Tables["t"].Rows != 4 || d.Tables["logs"].Rows != 3 {
			t.Fatalf("rows t=%d logs=%d", d.Tables["t"].Rows, d.Tables["logs"].Rows)
		}
		if len(rows["logs"]) != 0 {
			t.Fatal("a table nobody wants was handed over")
		}
		r := rows["t"]
		if len(r) != 4 {
			t.Fatalf("kept %d rows", len(r))
		}
		check := func(i, col int, s string, null bool) {
			t.Helper()
			if v := r[i][col]; v.S != s || v.Null != null {
				t.Errorf("row %d col %d = %+v, want %q null=%v", i, col, v, s, null)
			}
		}
		check(0, 0, "it's \"x\"\n;(),", false)
		check(0, 1, "1", false)
		check(0, 2, "", true) // a wanted column the table does not have
		check(0, 3, "-1.5", false)
		check(1, 0, "", true)
		check(1, 3, "A", false) // 0x41
		check(2, 0, "dbl'q", false)
		check(2, 3, "1e3", false)
		check(3, 0, "", true) // not in the INSERT's column list
		check(3, 1, "4", false)
	}
}

func TestReadDumpRejects(t *testing.T) {
	for name, in := range map[string]string{
		"empty":       "",
		"text":        "hello world\nthis is not sql\n",
		"m3u":         "#EXTM3U\n#EXTINF:-1,Channel\nhttp://example.com/1\n",
		"no tables":   "-- only a comment\n/*!40101 SET NAMES utf8 */;\nSET x=1;\n",
		"binary junk": "\x00\x01\x02\x03",
	} {
		if _, err := Read(strings.NewReader(in), nil, nil); !errors.Is(err, ErrNotDump) {
			t.Errorf("%s: err %v, want ErrNotDump", name, err)
		}
	}
	for name, in := range map[string]string{
		"cut in a row":    "CREATE TABLE `t` (`id` int);\nINSERT INTO `t` VALUES (1),(2",
		"cut in a string": "CREATE TABLE `t` (`id` int, `s` text);\nINSERT INTO `t` VALUES (1,'abc",
		"insert first":    "CREATE TABLE `a` (`id` int);\nINSERT INTO `b` VALUES (1);",
	} {
		_, err := Read(strings.NewReader(in), func(string, []string) []string { return []string{"id"} }, func(string, []Value) error { return nil })
		if err == nil || errors.Is(err, ErrNotDump) {
			t.Errorf("%s: err %v, want a parse error", name, err)
		}
	}
}

func TestReadDumpRowError(t *testing.T) {
	stop := errors.New("stop")
	_, err := Read(strings.NewReader(tinyDump), func(table string, cols []string) []string { return cols }, func(string, []Value) error { return stop })
	if !errors.Is(err, stop) {
		t.Fatalf("err %v", err)
	}
}

func TestParseCreateTable(t *testing.T) {
	name, cols, ok, err := parseCreateTable("TABLE IF NOT EXISTS `a``b` (`x` int, `y` decimal(10,2) DEFAULT '1,2', UNIQUE KEY `u` (`x`,`y`)) ENGINE=InnoDB")
	if err != nil || !ok || name != "a`b" || strings.Join(cols, ",") != "x,y" {
		t.Fatalf("%q %q %v %v", name, cols, ok, err)
	}
	if _, _, ok, _ := parseCreateTable("VIEW `v` AS SELECT 1"); ok {
		t.Fatal("a view is not a table")
	}
}

// FuzzRead: no input makes the reader panic or hang.
func FuzzRead(f *testing.F) {
	f.Add(tinyDump)
	f.Add(fixtureDump(fixedNow))
	f.Add("CREATE TABLE `t` (`a` int);\nINSERT INTO `t` VALUES ('\\")
	f.Fuzz(func(t *testing.T, in string) {
		_, _ = Read(strings.NewReader(in), func(string, []string) []string { return []string{"a", "id"} }, func(string, []Value) error { return nil })
	})
}

// TestReadDumpEdges: what mysqldump writes with other options, and files
// saved by other tools.
func TestReadDumpEdges(t *testing.T) {
	keepT := func(table string, cols []string) []string {
		if table == "t" {
			return []string{"id", "s"}
		}
		return nil
	}
	// --hex-blob: long 0x literals in a table nobody wants, and in a wanted column
	long := strings.Repeat("ab", 5000)
	in := "\xef\xbb\xbf-- dump saved with a BOM\n" +
		"CREATE TABLE `logs` (`id` int, `blob` blob);\nINSERT INTO `logs` VALUES (1,0x" + long + ");\n" +
		"CREATE TABLE `t` (`id` int, `s` blob, `other` text);\nINSERT INTO `t` VALUES (1,0x4142,'not kept');\n" +
		// --routines: a procedure body with semicolons between DELIMITER lines
		"DELIMITER ;;\nCREATE PROCEDURE `p`() BEGIN INSERT INTO nowhere VALUES (1); SELECT 2; END ;;\nDELIMITER ;\n" +
		"INSERT INTO `t` VALUES (2,'x;y','z');\n"
	d, rows := readAll(t, []byte(in), keepT)
	if d.Tables["logs"].Rows != 1 || len(rows["t"]) != 2 {
		t.Fatalf("logs %d, t %d", d.Tables["logs"].Rows, len(rows["t"]))
	}
	if rows["t"][0][1].S != "AB" || rows["t"][1][1].S != "x;y" {
		t.Fatalf("rows %+v", rows["t"])
	}
	// data only (--no-create-info): a clear error
	_, err := Read(strings.NewReader("INSERT INTO `lines` VALUES (1);\n"), keepT, func(string, []Value) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "table structure") {
		t.Fatalf("data-only dump: %v", err)
	}
}
