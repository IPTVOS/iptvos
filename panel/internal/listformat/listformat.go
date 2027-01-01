// Package listformat renders a line's channel list in the file formats that
// players and satellite receivers read: the type= of get.php and of
// /playlist/<user>/<password>/<type>. The values of type= stand in addresses
// that receivers and scripts saved long ago, so a key never changes its
// meaning.
//
// A format is a row of the table in formats.go: header, entry, footer, file
// name and content type. Everything a name could break (a line, a field, a
// quoted value, a shell script) is taken out of it by the row's own rule.
package listformat

import (
	"bufio"
	"strconv"
	"strings"
)

// Item is one entry of a list.
type Item struct {
	Name  string
	URL   string
	Logo  string
	Group string // the category's name
	EPG   string // the guide's channel id (M3U)
	Ref   string // the nine fields of an Enigma2 service reference after the service type
	Extra string // further #EXTINF attributes, already safe (M3U)
	Num   int    // the channel number (M3U)
}

// Vars is what a list says about itself.
type Vars struct {
	Server string // the panel's name: the bouquet's name on a receiver
	User   string // the line's name, in the file names that carry one
	Guide  string // the guide's address (M3U)
}

// Format is one row of the table.
type Format struct {
	Key     string // the value of type=
	Devices string // what reads it, as the panel names it
	Hint    string // how it gets onto the device: file | bouquet | script (the panel's setup hint)
	File    string // {user} the line's name, {server} the panel's name in lower case
	Mime    string

	Header string // {server}, {guide}
	Entry  string // {name} {title} {url} {logo} {group} {epg} {ref} {extra} {num}
	Group  string // written before the first entry of every category: {group}, {n} counts them in hex
	Footer string
	Sep    string // between two entries
	EOL    string // ends the header, every entry and the footer; "\n" inside a template stands for it

	Text func(string) string // makes a name safe for {name} and {group}; {title} is only kept on one line
	Link func(string) string // makes {url} and {logo} safe; nil: as they are

	LiveOnly bool // channels only, whatever key= asks for (a receiver's TV bouquet)
	Offered  bool // listed under "More devices" in the panel

	// a script: the list of format Of, wrapped by Script (the file's name on
	// the device, the list)
	Of     string
	Script func(file, list string) string

	entry, group []part
}

// part is a piece of a template: text, or the value named by key.
type part struct{ text, key string }

func compile(tpl string) []part {
	var out []part
	for tpl != "" {
		i := strings.IndexByte(tpl, '{')
		j := -1
		if i >= 0 {
			j = strings.IndexByte(tpl[i:], '}')
		}
		if i < 0 || j < 0 {
			out = append(out, part{text: tpl})
			break
		}
		key := tpl[i+1 : i+j]
		if !known[key] { // a brace that belongs to the format
			out = append(out, part{text: tpl[:i+1]})
			tpl = tpl[i+1:]
			continue
		}
		if i > 0 {
			out = append(out, part{text: tpl[:i]})
		}
		out = append(out, part{key: key})
		tpl = tpl[i+j+1:]
	}
	return out
}

var known = map[string]bool{"name": true, "title": true, "url": true, "logo": true, "group": true, "epg": true, "ref": true,
	"extra": true, "num": true, "n": true, "server": true, "guide": true}

var byKey = map[string]*Format{}

func init() {
	for i := range formats {
		f := &formats[i]
		if f.EOL == "" && f.Sep == "" {
			f.EOL = "\n"
		}
		if f.Text == nil {
			f.Text = OneLine
		}
		for _, tpl := range []*string{&f.Header, &f.Entry, &f.Group, &f.Footer} {
			*tpl = strings.ReplaceAll(*tpl, "\n", f.EOL)
		}
		f.entry, f.group = compile(f.Entry), compile(f.Group)
		if _, dup := byKey[f.Key]; dup {
			panic("listformat: " + f.Key + " twice")
		}
		byKey[f.Key] = f
	}
	for _, f := range formats {
		if f.Of != "" && byKey[f.Of] == nil {
			panic("listformat: " + f.Key + " wraps an unknown format")
		}
	}
}

// Lookup is the format a type= value names. ok is false for a value nobody
// knows; get.php then answers with M3U Plus, as it always did.
func Lookup(key string) (f *Format, ok bool) {
	f, ok = byKey[key]
	if !ok {
		f = byKey["m3u_plus"]
	}
	return f, ok
}

// Offered lists the formats of "More devices", in the table's order.
func Offered() []*Format {
	var out []*Format
	for i := range formats {
		if formats[i].Offered {
			out = append(out, &formats[i])
		}
	}
	return out
}

// DeviceLink is a format of "More devices" with a line's address of it.
type DeviceLink struct {
	Key  string `json:"key"`
	Name string `json:"name"` // the devices
	Hint string `json:"hint"` // file | bouquet | script
	File string `json:"file"` // the name the device expects
	URL  string `json:"url"`
}

// DeviceLinks lists the formats of "More devices" for a line; link is the
// line's address of a type=.
func DeviceLinks(v Vars, link func(key string) string) []DeviceLink {
	var out []DeviceLink
	for _, f := range Offered() {
		file := f
		if f.Of != "" { // a script: the file it writes on the device
			file = byKey[f.Of]
		}
		out = append(out, DeviceLink{Key: f.Key, Name: f.Devices, Hint: f.Hint, File: file.FileName(v), URL: link(f.Key)})
	}
	return out
}

// Channels tells whether the list holds channels only: a format that takes
// nothing else (LiveOnly), and every script. A script is built whole before
// it is sent, because the word that ends its list depends on the list; with
// the channels alone it stays small, whatever the library holds.
func (f *Format) Channels() bool { return f.LiveOnly || f.Script != nil }

// FileName is the name the list is downloaded under. Most receivers look for
// exactly this name.
func (f *Format) FileName(v Vars) string {
	return strings.NewReplacer("{user}", fileWord(v.User, false, "line"), "{server}", fileWord(v.Server, true, "iptvos")).Replace(f.File)
}

// fileWord keeps what is safe in a file name and in a header's quoted value.
func fileWord(s string, lower bool, empty string) string {
	if lower {
		s = strings.ToLower(s)
	}
	var sb strings.Builder
	gap := false
	for _, c := range s {
		ok := c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || (!lower && (c >= 'A' && c <= 'Z' || c == '-' || c == '.'))
		if !ok {
			gap = sb.Len() > 0
			continue
		}
		if gap {
			sb.WriteByte('_')
			gap = false
		}
		sb.WriteRune(c)
	}
	if out := strings.Trim(sb.String(), "."); out != "" {
		return out
	}
	return empty
}

// Render writes the list: the header, what items yields, the footer.
func (f *Format) Render(w *bufio.Writer, v Vars, items func(yield func(*Item))) {
	if f.Of != "" {
		of := byKey[f.Of]
		var sb strings.Builder
		bw := bufio.NewWriter(&sb)
		of.Render(bw, v, items)
		_ = bw.Flush()
		w.WriteString(f.Script(of.FileName(v), sb.String()))
		return
	}
	if f.Header != "" {
		w.WriteString(strings.NewReplacer("{server}", f.Text(v.Server), "{guide}", f.link(v.Guide)).Replace(f.Header))
		w.WriteString(f.EOL)
	}
	n, groups, last := 0, 0, ""
	items(func(it *Item) {
		if n > 0 {
			w.WriteString(f.Sep)
		}
		if len(f.group) > 0 && (n == 0 || it.Group != last) {
			last = it.Group
			groups++
			f.write(w, f.group, it, groups)
			w.WriteString(f.EOL)
		}
		n++
		f.write(w, f.entry, it, groups)
		w.WriteString(f.EOL)
	})
	if f.Footer != "" {
		w.WriteString(f.Footer)
		w.WriteString(f.EOL)
	}
}

func (f *Format) link(s string) string {
	if f.Link == nil {
		return s
	}
	return f.Link(s)
}

func (f *Format) write(w *bufio.Writer, parts []part, it *Item, groups int) {
	for _, p := range parts {
		switch p.key {
		case "":
			w.WriteString(p.text)
		case "name":
			w.WriteString(f.Text(it.Name))
		case "title":
			w.WriteString(OneLine(it.Name))
		case "group":
			w.WriteString(f.Text(it.Group))
		case "epg":
			w.WriteString(f.Text(it.EPG))
		case "url":
			w.WriteString(f.link(it.URL))
		case "logo":
			w.WriteString(f.link(it.Logo))
		case "ref":
			w.WriteString(it.Ref)
		case "extra":
			w.WriteString(it.Extra)
		case "num":
			w.WriteString(strconv.Itoa(it.Num))
		case "n":
			w.WriteString(strconv.FormatInt(int64(groups), 16))
		}
	}
}
