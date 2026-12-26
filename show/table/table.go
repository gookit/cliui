package table

import (
	"bytes"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/gookit/cliui/show/showcom"
	"github.com/gookit/color"
	"github.com/gookit/goutil/errorx"
	"github.com/gookit/goutil/strutil"
	"github.com/gookit/goutil/x/ccolor"
)

// Table a cli Table show
type Table struct {
	showcom.Base // use for internal
	// options ...
	opts *Options

	// Title for the table
	Title string
	// Heads the table head data
	Heads []*Cell
	// Heads []string
	// Rows table data rows
	Rows []*Row

	// 计算后的列宽
	colWidths  []int
	headHeight int // 表头高度
	// rowNumInjected 标记 prepare 是否已注入 "#" 表头与行号单元格
	rowNumInjected bool
}

// New create table
func New(title string, fns ...OptionFunc) *Table {
	t := &Table{Title: title, opts: NewOptions()}
	t.FormatFn = t.Format

	return t.WithOptions(fns...)
}

// WithOptions for table
func (t *Table) WithOptions(fns ...OptionFunc) *Table {
	for _, fn := range fns {
		fn(t.opts)
	}
	t.ResetFormat()
	return t
}

// WithStyle set table style
func (t *Table) WithStyle(style Style) *Table {
	t.opts.Style = style
	t.ResetFormat()
	return t
}

// ConfigStyle config the table style
func (t *Table) ConfigStyle(fn func(s *Style)) *Table {
	fn(&t.opts.Style)
	t.ResetFormat()
	return t
}

//
// region Set Data
//

// SetHeads column names to table
func (t *Table) SetHeads(names ...string) *Table {
	t.Heads = nil // reset before set
	for _, name := range names {
		t.AddHead(name)
	}
	t.ResetFormat()
	return t
}

// AddHead add head column to table
func (t *Table) AddHead(name string) *Table {
	t.Heads = append(t.Heads, NewCell(name))
	t.ResetFormat()
	return t
}

// PrependHead prepend head column
func (t *Table) PrependHead(name string) *Table {
	t.Heads = append([]*Cell{NewCell(name)}, t.Heads...)
	return t
}

// AddRow data to table
func (t *Table) AddRow(cols ...any) *Table {
	tr := &Row{
		Cells: make([]*Cell, 0, len(cols)),
	}

	for _, colVal := range cols {
		tr.Cells = append(tr.Cells, NewCell(colVal))
	}

	t.Rows = append(t.Rows, tr)
	t.ResetFormat()
	return t
}

// SetRows to table
func (t *Table) SetRows(rs any) *Table {
	t.Rows = nil // 清空现有行
	t.ResetFormat()

	switch v := rs.(type) {
	case [][]any:
		// 二维切片
		for _, row := range v {
			t.AddRow(row...)
		}
	case []map[string]any:
		// map 切片，需要建立表头（如果还没有）
		if len(t.Heads) == 0 {
			// 从第一个 map 中提取键作为表头
			if len(v) > 0 {
				for k := range v[0] {
					t.AddHead(k)
				}
			}
		}

		for _, m := range v {
			rowData := make([]any, len(t.Heads))
			for i, head := range t.Heads {
				rowData[i] = m[head.String()]
			}
			t.AddRow(rowData...)
		}
	case []any:
		// 一维切片，作为单行处理
		t.AddRow(v...)
	default:
		// 尝试使用反射处理其他类型
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Ptr {
			rv = rv.Elem()
		}
		t.setRowsByReflect(rv)
	}

	return t
}

// String format as string
func (t *Table) setRowsByReflect(rv reflect.Value) {
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		for i := 0; i < rv.Len(); i++ {
			elem := rv.Index(i)
			if elem.Kind() == reflect.Interface {
				elem = elem.Elem()
			}

			switch elem.Kind() {
			case reflect.Slice, reflect.Array:
				// 二维数组/切片
				rowData := make([]any, elem.Len())
				for j := 0; j < elem.Len(); j++ {
					rowData[j] = elem.Index(j).Interface()
				}
				t.AddRow(rowData...)
			case reflect.Map:
				// map 类型，需要建立表头（如果还没有）
				if len(t.Heads) == 0 {
					mapKeys := elem.MapKeys()
					for _, key := range mapKeys {
						t.AddHead(fmt.Sprintf("%v", key.Interface()))
					}
				}

				keyType := elem.Type().Key()
				rowData := make([]any, len(t.Heads))
				for i, head := range t.Heads {
					// look up by the head name, converted to the map key type
					keyVal := reflect.ValueOf(head.String())
					if !keyVal.Type().AssignableTo(keyType) {
						if keyVal.Type().ConvertibleTo(keyType) {
							keyVal = keyVal.Convert(keyType)
						} else {
							rowData[i] = ""
							continue
						}
					}

					mapVal := elem.MapIndex(keyVal)
					if mapVal.IsValid() {
						rowData[i] = mapVal.Interface()
					} else {
						rowData[i] = ""
					}
				}
				t.AddRow(rowData...)
			case reflect.Struct:
				// 结构体，需要建立表头（如果还没有）
				if len(t.Heads) == 0 {
					rt := elem.Type()
					for i := 0; i < rt.NumField(); i++ {
						field := rt.Field(i)
						rawTag := field.Tag.Get(t.opts.StructTag)
						if rawTag == "-" { // hidden field
							continue
						}

						// 获取 json 标签或字段名
						tagVal := formatTagVal(rawTag)
						if tagVal != "" {
							t.AddHead(tagVal)
						} else if field.PkgPath == "" { // 导出的字段
							t.AddHead(field.Name)
						}
					}
				}

				rowData := make([]any, len(t.Heads))
				rt := elem.Type()
				for i, head := range t.Heads {
					headName := head.String()
					// 查找匹配的字段
					for j := 0; j < rt.NumField(); j++ {
						field := rt.Field(j)
						tagVal := formatTagVal(field.Tag.Get(t.opts.StructTag))

						if tagVal != "" && tagVal == headName {
							rowData[i] = elem.Field(j).Interface()
							break
						} else if field.Name == headName && field.PkgPath == "" {
							rowData[i] = elem.Field(j).Interface()
							break
						}
					}
				}
				t.AddRow(rowData...)
			default:
				// 单个元素作为一行
				t.AddRow(elem.Interface())
			}
		}
	default:
		t.SetErr(errorx.Rf("Unsupported data type: %v", rv.Type()))
	}
}

func formatTagVal(tagVal string) string {
	if tagVal == "" || tagVal == "-" {
		return ""
	}
	// 处理 json 标签中的选项，如 "name,omitempty"
	if commaPos := strings.Index(tagVal, ","); commaPos != -1 {
		tagVal = tagVal[:commaPos]
	}
	return tagVal
}

// Render formatted message with newline
func (t *Table) Render() string {
	t.Format()
	return t.Buf.String()
}

// Format as string
func (t *Table) Format() {
	t.reset()

	t.prepare()

	t.formatHeader()

	t.formatBody()

	t.formatFooter()
}

func (t *Table) reset() {
	// 清空缓冲区
	t.InitBuffer()
	t.colWidths = nil
	t.headHeight = 0

	// 撤销上次 prepare 注入的 "#" 表头与行号单元格，保证 Format 幂等
	// （否则每次 Format 都会多出一列）
	if t.rowNumInjected {
		if len(t.Heads) > 0 && t.Heads[0].String() == "#" {
			t.Heads = t.Heads[1:]
		}
		for _, row := range t.Rows {
			if len(row.Cells) > 0 {
				row.Cells = row.Cells[1:]
			}
		}
		t.rowNumInjected = false
	}

	for _, head := range t.Heads {
		head.init = false
		head.width = 0
		head.height = 0
	}

	for _, row := range t.Rows {
		row.init = false
		row.Height = 0
		for _, cell := range row.Cells {
			cell.init = false
			cell.width = 0
			cell.height = 0
		}
	}
}

//
// region Prepare
//

// displayWidth is the visible width of s, ignoring gookit/color tags.
func displayWidth(s string) int {
	return strutil.Utf8Width(color.ClearTag(s))
}

// utf8ResizeTagged pads s to width using its visible width, keeping any color
// tags in the output. It never truncates.
func utf8ResizeTagged(s string, width int, align strutil.PosFlag) string {
	w := displayWidth(s)
	if w >= width {
		return s
	}

	pad := strings.Repeat(" ", width-w)
	switch align {
	case strutil.PosRight:
		return pad + s
	case strutil.PosMiddle:
		left := len(pad) / 2
		return pad[:left] + s + pad[left:]
	default: // left / auto
		return s + pad
	}
}

// compareNumeric compares two cell values as numbers. ok is false when either
// value is not numeric, so the caller can fall back to string comparison.
func compareNumeric(a, b string) (cmp int, ok bool) {
	fa, errA := strconv.ParseFloat(strings.TrimSpace(a), 64)
	fb, errB := strconv.ParseFloat(strings.TrimSpace(b), 64)
	if errA != nil || errB != nil {
		return 0, false
	}

	switch {
	case fa < fb:
		return -1, true
	case fa > fb:
		return 1, true
	default:
		return 0, true
	}
}

func (t *Table) calcColWidth(width, i int) int {
	// 自定义列宽
	if len(t.opts.ColumnWidths) > i && t.opts.ColumnWidths[i] > 0 {
		width = t.opts.ColumnWidths[i]
	}
	// 列L,R填充
	if t.opts.CellPadding != "" {
		width += len(t.opts.CellPadding) * 2
	}

	// 列最大宽度
	if t.opts.ColMaxWidth != 0 && width > t.opts.ColMaxWidth {
		width = t.opts.ColMaxWidth
	}
	return width
}

// fitColumn adds the cell padding to one line of a cell and resizes it to the column width.
//
// width includes the padding, see calcColWidth.
func (t *Table) fitColumn(line string, width int, align strutil.PosFlag) string {
	padding := t.opts.CellPadding
	contentW := width - len(padding)*2
	if contentW < 1 { // no space for the padding
		padding, contentW = "", width
	}

	// 截断模式
	if t.opts.OverflowFlag <= OverflowCut && displayWidth(line) > contentW {
		line = strutil.Utf8Truncate(color.ClearTag(line), contentW, "")
	}
	// 填充至 width 宽度（保留 color 标签）
	return utf8ResizeTagged(padding+line+padding, width, align)
}

func (t *Table) prepare() {
	// 如果需要显示行号，在表头前添加 "#"
	if t.opts.ShowRowNumber {
		t.PrependHead("#")
		t.rowNumInjected = true
	}

	// 计算列数 + init Rows,Cells
	colCount := len(t.Heads)
	for _, row := range t.Rows {
		if len(row.Cells) > colCount {
			colCount = len(row.Cells)
		}
		row.Init(t.opts)
	}

	// 初始化列宽数组
	colWidths := make([]int, colCount)

	// 计算表头列宽
	for i, head := range t.Heads {
		head.Init(t.opts)
		if head.height > t.headHeight {
			t.headHeight = head.height
		}
		width := t.calcColWidth(head.width, i)
		if width > colWidths[i] {
			colWidths[i] = width
		}
	}

	// 如果需要排序，对行进行排序
	sortColIdx := t.opts.SortColumn
	if sortColIdx >= 0 && sortColIdx < colCount {
		sort.SliceStable(t.Rows, func(i, j int) bool {
			// 确保索引有效
			if sortColIdx >= len(t.Rows[i].Cells) || sortColIdx >= len(t.Rows[j].Cells) {
				return false
			}

			valI := t.Rows[i].Cells[sortColIdx].String()
			valJ := t.Rows[j].Cells[sortColIdx].String()

			// sort numerically when both values are numbers
			if cmp, ok := compareNumeric(valI, valJ); ok {
				if t.opts.SortAscending {
					return cmp < 0
				}
				return cmp > 0
			}

			if t.opts.SortAscending {
				return valI < valJ
			}
			return valI > valJ
		})
	}

	// 如果显示行号，为每行添加行号单元格
	if t.opts.ShowRowNumber {
		for i, row := range t.Rows {
			rowNumCell := &Cell{Align: strutil.PosAuto, Val: fmt.Sprintf("%d", i)}
			row.Cells = append([]*Cell{rowNumCell}, row.Cells...)
		}
	}

	// 计算数据列宽
	for _, row := range t.Rows {
		for i, cell := range row.Cells {
			cellWidth := t.calcColWidth(cell.width, i)
			if cellWidth > colWidths[i] {
				colWidths[i] = cellWidth
			}
		}
	}

	// 为 Cell 设置宽度
	for _, row := range t.Rows {
		for i, cell := range row.Cells {
			if i < len(colWidths) {
				cell.width = colWidths[i]
			}
		}
	}

	// 启用换行时，按列宽对超宽单元格内容换行，并重新计算行高
	if t.opts.OverflowFlag == OverflowWrap {
		for i, head := range t.Heads {
			head.width = colWidths[i]
			head.wrapLines(t.opts)
			if head.height > t.headHeight {
				t.headHeight = head.height
			}
		}
		for _, row := range t.Rows {
			row.Height = 0
			for _, cell := range row.Cells {
				cell.wrapLines(t.opts)
				if cell.height > row.Height {
					row.Height = cell.height
				}
			}
		}
	}

	// 保存计算后的列宽到 table 实例
	t.colWidths = colWidths
}

//
// region Format
//

// Format as string
func (t *Table) formatHeader() {
	if len(t.Heads) == 0 && len(t.Rows) == 0 {
		return // 没有表头和数据，直接返回
	}

	buf := t.Buffer()
	opts := t.opts
	style := t.opts.Style

	// 如果有标题，先打印标题
	if t.Title != "" {
		buf.WriteString(ccolor.WrapTag(t.Title, opts.TitleColor) + "\n")
	}

	// 画顶部边框（如果需要）
	if opts.HasBorderFlag(BorderTop) {
		t.drawBorderLine(t.Buffer(), style.Border.TopLeft, style.Border.Top, style.Border.TopIntersect, style.Border.TopRight, true)
	}

	showBorderLeft := t.opts.HasBorderFlag(BorderLeft) && style.Border.Left > 0
	showBorderRight := t.opts.HasBorderFlag(BorderRight) && style.Border.Right > 0

	// 打印表头
	if len(t.Heads) > 0 {
		// 表头可能有多行，处理每一行
		for lineIdx := 0; lineIdx < t.headHeight; lineIdx++ {
			if showBorderLeft {
				buf.WriteRune(style.Border.Left) // 左边框
			}
			var coloredHead string

			for i, head := range t.Heads {
				var headStr string
				if lineIdx < len(head.lines) {
					headStr = head.lines[lineIdx]
				}

				// 使用显示宽度对齐表头内容，与表体保持一致（避免多字节被按字节截断）
				resized := t.fitColumn(headStr, t.colWidths[i], opts.Alignment)
				// 应用颜色（优先使用 FirstColor 给第一列）
				if i == 0 && opts.FirstColor != "" {
					// 表头第一列使用 FirstColor
					coloredHead = color.Sprintf("<%s>%s</>", opts.FirstColor, resized)
				} else if opts.HeadColor != "" {
					// 其他列使用 HeadColor
					coloredHead = color.Sprintf("<%s>%s</>", opts.HeadColor, resized)
				} else {
					coloredHead = resized
				}
				buf.WriteString(coloredHead)

				if i < len(t.Heads)-1 { // 不是最后一个元素
					buf.WriteRune(style.Border.Cell) // 列分隔符
				}
			}

			if showBorderRight {
				buf.WriteRune(style.Border.Right) // 右边框
			}
			buf.WriteByte('\n')
		}

		// 画表头分隔线（如果需要）
		if opts.HasBorderFlag(BorderHeader | BorderRows) {
			t.drawBorderLine(buf, style.Divider.Left, style.Border.Center, style.Divider.Intersect, style.Divider.Right, false)
			// } else if opts.HasBorderFlag(BorderRows) {
			// 	t.drawBorderLine(buf, style.Border.Right, style.Border.Center, style.Border.Cell, style.Border.Right)
		}

	} else if len(t.Heads) == 0 && len(t.Rows) > 0 {
		// 没有表头但有数据，仍可能需要画分隔线
		if opts.HasBorderFlag(BorderHeader) {
			t.drawBorderLine(buf, style.Divider.Left, style.Border.Center, style.Divider.Intersect, style.Divider.Right, false)
		}
	}
}

// Format as string
func (t *Table) formatBody() {
	buf := t.Buffer()
	opts := t.opts
	style := opts.Style

	showBorderLeft := t.opts.HasBorderFlag(BorderLeft) && style.Border.Left > 0
	showBorderRight := t.opts.HasBorderFlag(BorderRight) && style.Border.Right > 0

	for i, row := range t.Rows {
		// 为每个单元格准备行内容
		cellLines := make([][]string, len(row.Cells))
		for j, cell := range row.Cells {
			cellLines[j] = cell.lines
		}

		// 渲染每一行（对于多行单元格）
		for lineIdx := 0; lineIdx < row.Height; lineIdx++ {
			if showBorderLeft {
				buf.WriteRune(style.Border.Left) // 左边框
			}

			// 处理每列
			for j := 0; j < len(t.colWidths); j++ {
				var lineStr string
				if j < len(row.Cells) {
					lines := cellLines[j]
					if lineIdx < len(lines) {
						lineStr = lines[lineIdx]
					}

					// 添加列填充, 并根据列宽截断或填充内容
					lineStr = t.fitColumn(lineStr, row.Cells[j].width, row.Cells[j].Align)

					// 应用颜色（如果设置了行颜色或首列颜色）
					var coloredCell string
					if j == 0 && opts.FirstColor != "" {
						// 首列使用 FirstColor
						coloredCell = color.Sprintf("<%s>%s</>", opts.FirstColor, lineStr)
					} else if opts.RowColor != "" {
						// 其他列使用 RowColor
						coloredCell = color.Sprintf("<%s>%s</>", opts.RowColor, lineStr)
					} else {
						coloredCell = lineStr
					}
					buf.WriteString(coloredCell)
				} else {
					// 如果这一行没有足够的列，使用空格填充
					if j < len(t.colWidths) {
						buf.WriteString(strings.Repeat(" ", t.colWidths[j]))
					}
				}

				if j < len(t.colWidths)-1 { // 不是最后一个元素
					buf.WriteRune(style.Border.Cell) // 列分隔符
				}
			}

			if showBorderRight {
				buf.WriteRune(style.Border.Right) // 右边框
			}
			buf.WriteByte('\n')
		}

		// 画行分隔线（如果需要）
		if opts.HasBorderFlag(BorderRows) && i < len(t.Rows)-1 {
			t.drawBorderLine(buf, style.Border.Right, style.Border.Center, style.Divider.Intersect, style.Border.Right, false)
		}

	}
}

// Format as string
func (t *Table) formatFooter() {
	buf := t.Buffer()
	opts := t.opts
	style := opts.Style

	// 画底部边框（如果需要）
	if opts.HasBorderFlag(BorderBottom) {
		t.drawBorderLine(buf, style.Border.BottomLeft, style.Border.Bottom, style.Border.BottomIntersect, style.Border.BottomRight, true)
	}
}

// drawBorderLine draws a borderline with the given characters.
//
// When edge is true (a top/bottom border line), the left/right end characters
// are drawn whenever they are defined, so styles that define distinct corners
// (e.g. ┏┓╰╮) render them even when BorderLeft/BorderRight are not enabled.
func (t *Table) drawBorderLine(buf *bytes.Buffer, leftChar, centerChar, intersect, rightChar rune, edge bool) {
	if leftChar == 0 && rightChar == 0 {
		return // 如果没有边框字符，则跳过
	}

	drawLeft := leftChar > 0 && (edge || t.opts.HasBorderFlag(BorderLeft))
	drawRight := rightChar > 0 && (edge || t.opts.HasBorderFlag(BorderRight))

	if drawLeft {
		buf.WriteRune(leftChar) // 左边
	}

	for i, width := range t.colWidths {
		for j := 0; j < width; j++ {
			buf.WriteRune(centerChar)
		}
		if i < len(t.colWidths)-1 { // 不是最后一个列
			buf.WriteRune(intersect) // 列间分隔符
		}
	}

	if drawRight {
		buf.WriteRune(rightChar) // 右边
	}
	buf.WriteByte('\n')
}

//
// region Row and Cell
//

// Row represents a row in a table
type Row struct {
	init bool
	// Cells is the group of cell for the row
	Cells []*Cell

	// Height is the height of the row.
	//
	// Defaults to 0 - the height of the tallest cell(最高的单元格的高度)
	Height int
	// Separator for table columns
	// Separator rune
}

// Init for one row: calc cell width and height, row height
func (r *Row) Init(opts *Options) {
	if r.init {
		return
	}
	r.init = true

	for _, cell := range r.Cells {
		cell.Init(opts)
		// 获取行高度
		if cell.height > r.Height {
			r.Height = cell.height
		}
	}
}

// Cell represents a column in a row
type Cell struct {
	// Width custom set width of the cell.
	Width int
	// Wrap when true wraps the contents of the cell when the length exceeds the width
	//
	// default: auto - will inherit from the table options
	Wrap OverflowFlag
	// Align when true aligns contents to the right
	Align strutil.PosFlag

	// TODO 支持 跨列，跨行 设置

	init bool
	// Val is the cell data
	Val any
	// string cache of Val
	str string
	// val content width
	valWidth int
	// width for the cell, maybe not equal to valWidth
	width  int
	height int      // >= 1
	lines  []string // split by \n
}

// NewCell creates a new cell with the given value
func NewCell(val any) *Cell {
	return &Cell{Align: strutil.PosAuto, Val: val}
}

// Init for one cell
func (c *Cell) Init(opts *Options) {
	if c.init {
		return
	}
	c.init = true

	if c.Align == strutil.PosAuto {
		c.Align = opts.Alignment
	}
	if c.Wrap == OverflowAuto {
		c.Wrap = opts.OverflowFlag
	}

	// conv value to string.
	s := c.String()
	// 去除空格
	if opts.TrimSpace {
		c.str = strings.TrimSpace(s)
	}

	c.lines = strings.Split(c.str, "\n")
	c.calcWH()
}

// calc width and height of the cell
func (c *Cell) calcWH() {
	c.height = 0
	c.width = c.Width

	for _, s := range c.lines {
		c.height++
		w := displayWidth(s)
		if w > c.width {
			c.width = w
		}
	}
	c.valWidth = c.width
}

// wrapLines splits the cell content into lines that fit c.width when
// OverflowWrap is enabled. It is a no-op for other overflow modes.
func (c *Cell) wrapLines(opts *Options) {
	wrap := c.Wrap
	if wrap == OverflowAuto {
		wrap = opts.OverflowFlag
	}
	if wrap != OverflowWrap {
		return
	}

	// c.width is the full column width (including CellPadding), so wrap to the
	// remaining text area.
	contentW := c.width - len(opts.CellPadding)*2
	if contentW < 1 {
		contentW = c.width
	}
	if contentW < 1 || c.valWidth <= contentW {
		return
	}

	var lines []string
	for _, line := range c.lines {
		lines = append(lines, wrapByWidth(line, contentW)...)
	}
	c.lines = lines
	c.height = len(lines)
}

// wrapByWidth splits s into chunks whose display width does not exceed width.
func wrapByWidth(s string, width int) []string {
	if width <= 0 {
		return []string{s}
	}

	lines := make([]string, 0, 1)
	cur := make([]rune, 0, width)
	curW := 0
	for _, r := range s {
		rw := strutil.RunesWidth([]rune{r})
		if curW+rw > width && len(cur) > 0 {
			lines = append(lines, string(cur))
			cur = cur[:0]
			curW = 0
		}

		cur = append(cur, r)
		curW += rw
	}

	return append(lines, string(cur))
}

// String returns the string formatted representation of the cell
func (c *Cell) String() string {
	if c.str == "" {
		c.str = c.toString()
	}
	return c.str
}

func (c *Cell) toString() string {
	if c.Val == nil {
		return ""
	}
	if s, ok := c.Val.(string); ok {
		return s
	}
	return strutil.SafeString(c.Val)
}
