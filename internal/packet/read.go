package packet

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const (
	MaxRows = 100
	MaxFile = 4 << 20
)

// Row is one 红包 of a file, with where it is in it.
type Row struct {
	Line   int
	Values Values
}

// decode gives the text of a file: UTF-8, or the GBK a Chinese Excel saves.
func decode(raw []byte) (string, error) {
	if len(raw) > MaxFile {
		return "", errors.New("文件太大了")
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(raw) {
		s, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
		if err != nil || bytes.ContainsRune(s, utf8.RuneError) {
			return "", errors.New("认不出文件的编码，请存成 UTF-8")
		}
		raw = s
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return "", errors.New("这不是文本文件；Excel 表格要另存为 CSV")
	}
	return string(raw), nil
}

// ReadRows reads a table by its extension: .json is a list of objects, .txt
// has its columns apart by tabs or |, anything else is CSV.
func ReadRows(name string, raw []byte) ([]Row, error) {
	text, err := decode(raw)
	if err != nil {
		return nil, err
	}
	var rows []Row
	switch lower := strings.ToLower(name); {
	case strings.HasSuffix(lower, ".json"):
		rows, err = readJSON(text)
	case strings.HasSuffix(lower, ".txt"):
		rows, err = readText(text)
	case strings.HasSuffix(lower, ".xlsx"), strings.HasSuffix(lower, ".xls"):
		err = errors.New("读不了 Excel 文件，请另存为 CSV")
	default:
		rows, err = readCSV(text)
	}
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errors.New("文件里没有红包")
	}
	if len(rows) > MaxRows {
		return nil, fmt.Errorf("一次最多发 %d 个，文件里有 %d 个", MaxRows, len(rows))
	}
	return rows, nil
}

// header reads the column names.
func header(cells []string) ([]string, error) {
	var ids []string
	var bad []error
	for _, c := range cells {
		if strings.TrimSpace(c) == "" { // a column with no name may only be empty
			ids = append(ids, "")
			continue
		}
		f, err := Lookup(c)
		switch {
		case err != nil:
			bad = append(bad, fmt.Errorf("第 1 行：%w", err))
		case slices.Contains(ids, f.ID):
			bad = append(bad, fmt.Errorf("第 1 行：「%s」这一列写了两次", f.Name()))
		}
		ids = append(ids, f.ID)
	}
	return ids, errors.Join(bad...)
}

// cells puts one line under its header. An empty cell says nothing, so that
// the template's setting stands.
func cells(ids, line []string, n int) (Row, error) {
	r := Row{Line: n, Values: Values{}}
	for i, c := range line {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if i >= len(ids) || ids[i] == "" {
			return r, fmt.Errorf("第 %d 行：第 %d 列没有列名；内容里有分隔符的话，要用引号包起来", n, i+1)
		}
		r.Values[ids[i]] = c
	}
	return r, nil
}

func readCSV(text string) ([]Row, error) {
	cr := csv.NewReader(strings.NewReader(text))
	cr.FieldsPerRecord = -1
	var ids []string
	var rows []Row
	var bad []error
	for {
		line, err := cr.Read()
		if err == io.EOF {
			return rows, errors.Join(bad...)
		}
		if err != nil {
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				return nil, fmt.Errorf("第 %d 行：引号没有配对", pe.StartLine)
			}
			return nil, err
		}
		n, _ := cr.FieldPos(0)
		if ids == nil {
			if ids, err = header(line); err != nil {
				return nil, err
			}
			continue
		}
		r, err := cells(ids, line, n)
		if err != nil {
			bad = append(bad, err)
		} else if len(r.Values) > 0 {
			rows = append(rows, r)
		}
	}
}

func readText(text string) ([]Row, error) {
	var ids []string
	var rows []Row
	var bad []error
	sep := "|"
	for i, l := range strings.Split(text, "\n") {
		l = strings.TrimSuffix(l, "\r")
		if strings.TrimSpace(l) == "" {
			continue
		}
		if ids == nil {
			if strings.Contains(l, "\t") {
				sep = "\t"
			}
			var err error
			if ids, err = header(strings.Split(l, sep)); err != nil {
				return nil, err
			}
			continue
		}
		r, err := cells(ids, strings.Split(l, sep), i+1)
		if err != nil {
			bad = append(bad, err)
		} else if len(r.Values) > 0 {
			rows = append(rows, r)
		}
	}
	return rows, errors.Join(bad...)
}

func readJSON(text string) ([]Row, error) {
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	var list []map[string]any
	if err := d.Decode(&list); err != nil {
		return nil, errors.New("JSON 要是一个数组，每个红包一个对象")
	}
	var rows []Row
	var bad []error
	for i, m := range list {
		v, err := named(m)
		if err != nil {
			bad = append(bad, fmt.Errorf("第 %d 个：%w", i+1, err))
			continue
		}
		rows = append(rows, Row{Line: i + 1, Values: v})
	}
	return rows, errors.Join(bad...)
}

// named puts settings under their field IDs.
func named(m map[string]any) (Values, error) {
	v := Values{}
	var bad []error
	for _, k := range slices.Sorted(mapKeys(m)) {
		f, err := Lookup(k)
		if err != nil {
			bad = append(bad, err)
			continue
		}
		if _, twice := v[f.ID]; twice {
			bad = append(bad, fmt.Errorf("「%s」写了两次", f.Name()))
		}
		v[f.ID] = m[k]
	}
	return v, errors.Join(bad...)
}

func mapKeys(m map[string]any) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// bareKey is a key TOML would want quoted: one with anything but ASCII in it.
var bareKey = regexp.MustCompile(`^(\s*)([^\s"'#=\[\]]*[^\x00-\x7f"'#=\[\]\s][^\s"'#=\[\]]*)(\s*=)`)

// quoteKeys lets a template say 标题 = "…": TOML takes such a key only in
// quotes. Lines inside a multi-line text are left as they are.
func quoteKeys(text string) string {
	lines := strings.Split(text, "\n")
	in := ""
	for i, l := range lines {
		rest := l
		if in == "" {
			lines[i] = bareKey.ReplaceAllString(l, `$1"$2"$3`)
		}
		for rest != "" {
			if in != "" {
				_, after, ok := strings.Cut(rest, in)
				if !ok {
					break
				}
				in, rest = "", after
				continue
			}
			a, b := strings.Index(rest, `"""`), strings.Index(rest, `'''`)
			if a < 0 && b < 0 {
				break
			}
			if b < 0 || a >= 0 && a < b {
				in, rest = `"""`, rest[a+3:]
			} else {
				in, rest = `'''`, rest[b+3:]
			}
		}
	}
	return strings.Join(lines, "\n")
}

// ReadTemplate reads a template: the same settings, in TOML.
func ReadTemplate(raw []byte) (Values, error) {
	text, err := decode(raw)
	if err != nil {
		return nil, err
	}
	m := map[string]any{}
	if err := toml.Unmarshal([]byte(quoteKeys(text)), &m); err != nil {
		var de *toml.DecodeError
		if errors.As(err, &de) {
			row, _ := de.Position()
			return nil, fmt.Errorf("第 %d 行写得不对（文字要用引号包起来）", row)
		}
		return nil, errors.New("模板写得不对")
	}
	v, err := named(m)
	if err == nil {
		if _, ok := v[TemplateField]; ok {
			err = errors.New("模板里不能再写模板")
		}
	}
	return v, err
}

// WriteTemplate writes settings as a template, in the order of Fields. The
// 口令 are left out: two 红包 with the same one are both found by it.
func WriteTemplate(v Values) []byte {
	var b bytes.Buffer
	for _, f := range slices.Concat(Fields, dripOnly) {
		x, ok := v[f.ID]
		if !ok || f.ID == "passwords" {
			continue
		}
		s, err := toml.Marshal(map[string]any{"x": x})
		if err != nil {
			continue
		}
		b.WriteString(f.Name() + strings.TrimPrefix(string(s), "x"))
	}
	return b.Bytes()
}
