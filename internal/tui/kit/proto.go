package kit

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/protodoc"
)

// Humanize returns a field name or an enum value name as words, such as "Expires in seconds" for expires_in_seconds.
func Humanize(name string) string {
	words := strings.FieldsFunc(name, func(r rune) bool { return r == '_' || r == '-' || r == '.' })
	if len(words) == 0 {
		return name
	}
	for i, w := range words {
		w = strings.ToLower(w)
		if short, ok := initialisms[w]; ok {
			words[i] = short
			continue
		}
		if i == 0 {
			r := []rune(w)
			r[0] = unicode.ToUpper(r[0])
			w = string(r)
		}
		words[i] = w
	}
	return strings.Join(words, " ")
}

// initialisms maps the lowercase words in names to their usual spelling.
var initialisms = map[string]string{
	"id": "ID", "ids": "IDs", "url": "URL", "urls": "URLs", "api": "API", "mcp": "MCP", "pid": "PID", "os": "OS", "cpu": "CPU",
	"json": "JSON", "yaml": "YAML", "http": "HTTP", "https": "HTTPS", "ssh": "SSH", "tts": "speech", "stt": "recognition",
	"lsp": "LSP", "oauth": "OAuth", "uid": "UID", "ip": "IP", "tls": "TLS", "sha256": "SHA-256", "ui": "UI", "pr": "PR",
	"vnc": "VNC", "gpu": "GPU", "ram": "RAM", "llm": "model", "cwd": "folder", "dir": "folder", "env": "environment",
	"ms": "ms", "utc": "UTC", "pdf": "PDF", "csv": "CSV", "html": "HTML", "sql": "SQL", "uri": "URI", "mime": "MIME",
}

// Enum returns an enum value as words, such as "Signed in" for STATE_SIGNED_IN. It returns an empty string for an unspecified
// value.
func Enum(value protoreflect.Enum) string {
	d := value.Descriptor().Values().ByNumber(value.Number())
	if d == nil {
		return strconv.Itoa(int(value.Number()))
	}
	return EnumText(d)
}

// EnumText returns an enum value as words, without the enum's name as a prefix. It returns an empty string for an unspecified
// value.
func EnumText(value protoreflect.EnumValueDescriptor) string {
	name := enumTail(value)
	if name == "UNSPECIFIED" || name == "UNKNOWN" && value.Number() == 0 {
		return ""
	}
	return Humanize(name)
}

// enumTail returns an enum value's name without the prefix that all values in its enum share.
func enumTail(value protoreflect.EnumValueDescriptor) string {
	name := string(value.Name())
	values := value.Parent().(protoreflect.EnumDescriptor).Values()
	prefix := string(values.Get(0).Name())
	for i := 1; i < values.Len() && prefix != ""; i++ {
		other := string(values.Get(i).Name())
		for !strings.HasPrefix(other, prefix) {
			cut := strings.LastIndexByte(strings.TrimSuffix(prefix, "_"), '_')
			if cut < 0 {
				prefix = ""
				break
			}
			prefix = prefix[:cut+1]
		}
	}
	if values.Len() == 1 {
		if cut := strings.LastIndexByte(prefix, '_'); cut >= 0 {
			prefix = prefix[:cut+1]
		} else {
			prefix = ""
		}
	}
	if !strings.HasSuffix(prefix, "_") {
		if cut := strings.LastIndexByte(prefix, '_'); cut >= 0 {
			prefix = prefix[:cut+1]
		} else {
			prefix = ""
		}
	}
	return strings.TrimPrefix(name, prefix)
}

// timeNames lists the number fields that contain a point in time, and spanUnits lists the name endings for fields that contain a
// duration.
var (
	timeNames = map[string]bool{
		"at": true, "since": true, "until": true, "started": true, "finished": true, "updated": true, "created": true,
		"expires": true, "deadline": true, "time": true, "modified": true, "ended": true, "seen": true, "installed": true,
		"last_run": true, "next_run": true, "last_used": true, "saved": true, "opened": true, "closed": true, "due": true,
	}
	spanUnits = []struct {
		suffix string
		unit   time.Duration
	}{{"_ms", time.Millisecond}, {"_millis", time.Millisecond}, {"_seconds", time.Second}, {"_secs", time.Second},
		{"_minutes", time.Minute}, {"_hours", time.Hour}, {"_days", 24 * time.Hour}}
)

// FieldText returns a field's value as one line: a time as a date, a number of bytes as a size, an enum as words.
func FieldText(fd protoreflect.FieldDescriptor, v protoreflect.Value) string {
	name := string(fd.Name())
	switch fd.Kind() {
	case protoreflect.BoolKind:
		if v.Bool() {
			return T("Yes")
		}
		return T("No")
	case protoreflect.EnumKind:
		if d := fd.Enum().Values().ByNumber(v.Enum()); d != nil {
			return or(EnumText(d), "-")
		}
		return strconv.Itoa(int(v.Enum()))
	case protoreflect.StringKind:
		return v.String()
	case protoreflect.BytesKind:
		return Size(float64(len(v.Bytes())))
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		if strings.Contains(name, "cost") || strings.Contains(name, "usd") {
			return "$" + strconv.FormatFloat(v.Float(), 'f', 4, 64)
		}
		return Number(v.Float())
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return messageLine(v.Message())
	}
	var n int64
	switch fd.Kind() {
	case protoreflect.Uint32Kind, protoreflect.Uint64Kind, protoreflect.Fixed32Kind, protoreflect.Fixed64Kind:
		n = int64(v.Uint())
	default:
		n = v.Int()
	}
	switch {
	case (timeNames[name] || strings.HasSuffix(name, "_at") || strings.HasSuffix(name, "_time")) && n > 1e9:
		return When(Epoch(n))
	case name == "size" || name == "bytes" || strings.HasSuffix(name, "_bytes") || strings.HasSuffix(name, "_size"):
		return Size(float64(n))
	}
	for _, u := range spanUnits {
		if strings.HasSuffix(name, u.suffix) {
			return Span(time.Duration(n) * u.unit)
		}
	}
	return strconv.FormatInt(n, 10)
}

// messageLine returns a message as one line: a time or a duration as words, and anything else as JSON.
func messageLine(m protoreflect.Message) string {
	switch m.Descriptor().FullName() {
	case "google.protobuf.Timestamp":
		seconds := m.Get(m.Descriptor().Fields().ByName("seconds")).Int()
		nanos := m.Get(m.Descriptor().Fields().ByName("nanos")).Int()
		return When(time.Unix(seconds, nanos))
	case "google.protobuf.Duration":
		seconds := m.Get(m.Descriptor().Fields().ByName("seconds")).Int()
		nanos := m.Get(m.Descriptor().Fields().ByName("nanos")).Int()
		return Span(time.Duration(seconds)*time.Second + time.Duration(nanos))
	}
	return JSON(m.Interface())
}

// JSON returns a message as JSON on one line.
func JSON(m proto.Message) string {
	out, err := protojson.MarshalOptions{}.Marshal(m)
	if err != nil {
		return err.Error()
	}
	return string(out)
}

// PrettyJSON returns a message as JSON over several lines.
func PrettyJSON(m proto.Message) string {
	out, err := protojson.MarshalOptions{Multiline: true, Indent: "  "}.Marshal(m)
	if err != nil {
		return err.Error()
	}
	return string(out)
}

// DetailProps are the props for Detail.
type DetailProps struct {
	Message proto.Message     // The message to show
	Skip    []string          // Field paths to leave out, such as "state" or "usage.cost"
	Only    []string          // Names of the top-level fields to show. If it is empty, all fields show.
	Empty   bool              // Also shows the fields that are not set
	Labels  map[string]string // Replacement field names, by path
}

// Detail shows everything in a message as a list of names and values, with nested messages indented below their names. A view uses
// it for a server answer that does not need its own layout.
func Detail(props DetailProps) element.Node {
	if props.Message == nil || !props.Message.ProtoReflect().IsValid() {
		return nil
	}
	return detail(props)
}

// DetailOf is Detail with every set field shown.
func DetailOf(m proto.Message) element.Node {
	return Detail(DetailProps{Message: m})
}

// detailRow is one line in a Detail.
type detailRow struct {
	depth int
	label string
	value string
	hint  string
	block bool // The value gets separate lines below the label
}

var detail = component.New(func(c *state.Ctx, props DetailProps) element.Node {
	theme := state.Use(c, app.Theme)
	rows := detailRows(props.Message.ProtoReflect(), "", 0, props)
	if len(rows) == 0 {
		return Quiet(T("Nothing is set."))
	}
	wide := 0
	for _, r := range rows {
		wide = max(wide, 2*r.depth+len([]rune(r.label)))
	}
	wide = min(wide, 34)
	quiet := style.Ink{FG: theme.FGSecondary}
	out := make([]element.Node, 0, len(rows))
	for _, r := range rows {
		label := strings.Repeat("  ", r.depth) + r.label
		switch {
		case r.block:
			out = append(out, component.Text(label, style.Style{Ink: quiet}))
			out = append(out, component.Box(component.Props{Padding: style.Edges{Left: style.Cells(2*r.depth + 2)}},
				component.Text(r.value)))
		case r.value == "":
			out = append(out, component.Text(label, style.Style{Ink: style.Ink{FG: theme.FGHighlight}}))
		default:
			out = append(out, component.Row(component.Props{Gap: 2, Tooltip: r.hint},
				component.Text(label, style.Style{Ink: quiet, Width: style.Cells(wide), FlexShrink: style.Off, TextWrap: style.WrapTruncate}),
				component.Text(r.value, style.Style{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}),
			))
		}
	}
	return component.Selectable(component.SelectableProps{}, component.Col(component.Props{}, out...))
})

// detailRows returns a message's lines, including the lines for its nested messages.
func detailRows(m protoreflect.Message, path string, depth int, props DetailProps) []detailRow {
	var rows []detailRow
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		at := string(fd.Name())
		if path != "" {
			at = path + "." + at
		}
		if skipped(at, path == "", string(fd.Name()), props) {
			continue
		}
		if !m.Has(fd) && !props.Empty {
			continue
		}
		label := or(props.Labels[at], Humanize(string(fd.Name())))
		hint := protodoc.For(fd)
		v := m.Get(fd)
		switch {
		case fd.IsMap():
			keys := make([]string, 0, v.Map().Len())
			values := map[string]protoreflect.Value{}
			v.Map().Range(func(k protoreflect.MapKey, value protoreflect.Value) bool {
				keys = append(keys, k.String())
				values[k.String()] = value
				return true
			})
			sort.Strings(keys)
			rows = append(rows, detailRow{depth: depth, label: label, value: countOf(len(keys), !m.Has(fd)), hint: hint})
			for _, k := range keys {
				if fd.MapValue().Message() != nil && !wellKnown(fd.MapValue().Message()) {
					rows = append(rows, detailRow{depth: depth + 1, label: k})
					rows = append(rows, detailRows(values[k].Message(), at, depth+2, props)...)
					continue
				}
				rows = append(rows, scalarRow(depth+1, k, FieldText(fd.MapValue(), values[k]), ""))
			}
		case fd.IsList():
			list := v.List()
			if fd.Message() != nil && !wellKnown(fd.Message()) {
				rows = append(rows, detailRow{depth: depth, label: label, value: countOf(list.Len(), true), hint: hint})
				for j := range list.Len() {
					inner := detailRows(list.Get(j).Message(), at, depth+2, props)
					rows = append(rows, detailRow{depth: depth + 1, label: fmt.Sprintf("%d", j+1)})
					rows = append(rows, inner...)
				}
				continue
			}
			items := make([]string, list.Len())
			for j := range list.Len() {
				items[j] = FieldText(fd, list.Get(j))
			}
			joined := strings.Join(items, ", ")
			if len(joined) > 120 || strings.Contains(joined, "\n") {
				joined = strings.Join(items, "\n")
			}
			rows = append(rows, scalarRow(depth, label, or(joined, "-"), hint))
		case fd.Message() != nil && !wellKnown(fd.Message()):
			inner := detailRows(v.Message(), at, depth+1, props)
			if len(inner) == 0 && !props.Empty {
				if m.Has(fd) {
					rows = append(rows, scalarRow(depth, label, T("Yes"), hint))
				}
				continue
			}
			rows = append(rows, detailRow{depth: depth, label: label, hint: hint})
			rows = append(rows, inner...)
		default:
			rows = append(rows, scalarRow(depth, label, or(FieldText(fd, v), "-"), hint))
		}
	}
	return rows
}

// scalarRow returns a value's line. A long value gets separate lines below its label.
func scalarRow(depth int, label, value, hint string) detailRow {
	return detailRow{depth: depth, label: label, value: value, hint: hint, block: strings.Contains(value, "\n") || len(value) > 160}
}

// countOf returns a dash for an empty list or map, and an empty string if items follow.
func countOf(n int, _ bool) string {
	if n == 0 {
		return "-"
	}
	return ""
}

// skipped reports whether a Detail leaves a field out.
func skipped(at string, top bool, name string, props DetailProps) bool {
	for _, s := range props.Skip {
		if s == at {
			return true
		}
	}
	if top && len(props.Only) > 0 {
		for _, o := range props.Only {
			if o == name {
				return false
			}
		}
		return true
	}
	return false
}

// wellKnown reports whether a message is shown as a single value: a time, a duration, or free JSON.
func wellKnown(d protoreflect.MessageDescriptor) bool {
	switch d.FullName() {
	case "google.protobuf.Timestamp", "google.protobuf.Duration", "google.protobuf.Struct", "google.protobuf.Value",
		"google.protobuf.ListValue", "google.protobuf.Any", "google.protobuf.Empty":
		return true
	}
	return false
}
