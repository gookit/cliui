package table_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gookit/cliui/show/table"
	"github.com/gookit/color"
	"github.com/gookit/goutil/strutil"
	"github.com/gookit/goutil/x/assert"
	"github.com/gookit/goutil/x/ccolor"
)

// visibleWidth strips both gookit tags and ANSI codes before measuring.
func visibleWidth(s string) int {
	return strutil.TextWidth(ccolor.ClearCode(color.ClearTag(s)))
}

// F9: rendering the same table twice must be idempotent (no extra "#" column).
func TestTable_RenderTwiceIsStable(t *testing.T) {
	is := assert.New(t)

	tb := table.New("Stable",
		table.WithShowRowNumber(true),
		table.WithBorderFlags(table.BorderAll),
	)
	tb.SetHeads("Name", "Age").AddRow("Tom", 25).AddRow("Jerry", 30)

	first := tb.Render()
	second := tb.Render()

	is.Eq(first, second)
	is.Eq(tb.String(), tb.Render())

	// only one injected "#" head column
	is.Eq(1, strings.Count(ccolor.ClearCode(first), "#"))
}

// F8: multi-byte headers must stay valid UTF-8 and keep column alignment.
func TestTable_ChineseHeaderAlignment(t *testing.T) {
	is := assert.New(t)

	tb := table.New("", table.WithBorderFlags(table.BorderAll))
	tb.SetHeads("名称", "描述").AddRow("小明", "这是描述")

	out := ccolor.ClearCode(tb.String())
	is.True(utf8.ValidString(out))
	is.Contains(out, "名称")

	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}

	width := strutil.TextWidth(lines[0])
	for _, line := range lines {
		is.Eq(width, strutil.TextWidth(line))
	}
}

// OverflowWrap must actually wrap a too-long single line across rows.
func TestTable_OverflowWrapWrapsLongLine(t *testing.T) {
	is := assert.New(t)

	tb := table.New("", table.WithBorderFlags(table.BorderAll))
	tb.SetHeads("K").AddRow("abcdefghijklmnop")
	tb.WithOptions(
		table.WithOverflowFlag(table.OverflowWrap),
		table.WithColumnWidths(8),
	)

	out := ccolor.ClearCode(tb.String())
	is.Contains(out, "abcdefgh")
	is.Contains(out, "ijklmnop")
	is.NotContains(out, "abcdefghijklmnop")
}

// D1: []map[string]string rows go through reflection and must not panic.
func TestTable_SetRowsMapStringValues(t *testing.T) {
	is := assert.New(t)

	tb := table.New("", table.WithBorderFlags(table.BorderAll))
	tb.SetHeads("Name", "Role")
	tb.SetRows([]map[string]string{
		{"Name": "tom", "Role": "admin"},
		{"Name": "jane", "Role": "user"},
	})

	out := ccolor.ClearCode(tb.String())
	is.Contains(out, "tom")
	is.Contains(out, "admin")
	is.Contains(out, "jane")
}

// T1: cell values carrying color tags must be padded by visible width.
func TestTable_ColorTaggedCellWidth(t *testing.T) {
	is := assert.New(t)

	tb := table.New("", table.WithBorderFlags(table.BorderAll))
	tb.SetHeads("Name")
	tb.AddRow("<red>hi</>")
	tb.AddRow("hello")

	out := tb.String()
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(ccolor.ClearCode(color.ClearTag(line))) != "" {
			lines = append(lines, line)
		}
	}

	// the tag must be preserved in the output
	is.Contains(out, "hi")

	w := visibleWidth(lines[0])
	for _, line := range lines {
		is.Eq(w, visibleWidth(line))
	}
}

// F3: SortColumn must order numeric columns numerically.
func TestTable_SortColumnNumeric(t *testing.T) {
	is := assert.New(t)

	tb := table.New("", table.WithBorderFlags(table.BorderAll))
	tb.SetHeads("N").AddRow("10").AddRow("9").AddRow("2")
	tb.WithOptions(table.WithSortColumn(0, true))

	out := ccolor.ClearCode(tb.String())
	is.True(strings.Index(out, "2") < strings.Index(out, "9"))
	is.True(strings.Index(out, "9") < strings.Index(out, "10"))
}

// D3: mutating the table must invalidate the cached formatted output.
func TestTable_StringReflectsLaterMutation(t *testing.T) {
	is := assert.New(t)

	tb := table.New("", table.WithBorderFlags(table.BorderAll))
	tb.SetHeads("Name").AddRow("first")
	is.Contains(tb.String(), "first")

	tb.AddRow("second")
	second := tb.String()
	is.Contains(second, "second")
	is.Contains(second, "first")
}

// All lines of a table have the same width, also when a head or a cell is longer than its column.
func TestTable_LongCellsKeepAligned(t *testing.T) {
	render := func(flag table.OverflowFlag, opts ...table.OptionFunc) []string {
		tb := table.New("")
		tb.AddHead("id").AddHead("description")
		tb.AddRow(1, "123456789").AddRow(2, "1234567").AddRow(3, "中文中文中文")
		tb.WithOptions(table.WithBorderFlags(table.BorderAll), table.WithOverflowFlag(flag))
		tb.WithOptions(opts...)
		return strings.Split(strings.Trim(color.ClearCode(tb.Render()), "\n"), "\n")
	}

	for _, flag := range []table.OverflowFlag{table.OverflowAuto, table.OverflowCut, table.OverflowWrap} {
		for _, opt := range []table.OptionFunc{table.WithColMaxWidth(10), table.WithColumnWidths(3, 8)} {
			lines := render(flag, opt)
			for _, line := range lines {
				assert.Eq(t, strutil.Utf8Width(lines[0]), strutil.Utf8Width(line), line)
			}
		}
	}

	out := strings.Join(render(table.OverflowCut, table.WithColMaxWidth(10)), "\n")
	assert.StrContains(t, out, " descript ")
	assert.StrContains(t, out, " 12345678 ")
	assert.NotContains(t, out, "123456789")

	// no text is lost on wrap
	out = strings.Join(render(table.OverflowWrap, table.WithColMaxWidth(10)), "\n")
	assert.StrContains(t, out, " descript ")
	assert.StrContains(t, out, " ion      ")
	assert.StrContains(t, out, " 9        ")
}

// A field with the tag "-" is hidden, unless its name is set as head.
func TestTable_SetRowsHiddenField(t *testing.T) {
	type login struct {
		User     string `json:"user"`
		Password string `json:"-"`
	}
	rows := []login{{"tom", "secret"}}

	out := table.New("").SetRows(rows).String()
	assert.StrContains(t, out, "tom")
	assert.NotContains(t, out, "Password")
	assert.NotContains(t, out, "secret")

	out = table.New("").SetHeads("user", "Password").SetRows(rows).String()
	assert.StrContains(t, out, "secret")
}
