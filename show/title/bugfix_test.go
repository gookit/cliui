package title_test

import (
	"strings"
	"testing"

	"github.com/gookit/cliui/show/title"
	"github.com/gookit/color"
	"github.com/gookit/goutil/strutil"
	"github.com/gookit/goutil/x/assert"
)

// F10: content line width must equal the configured width for all alignments.
func TestTitle_ContentWidthMatchesWidth(t *testing.T) {
	cases := []struct {
		name string
		fns  []title.OptionFunc
	}{
		{"left", nil},
		{"center", []title.OptionFunc{title.WithAlignCenter()}},
		{"right", []title.OptionFunc{title.WithAlignRight()}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			is := assert.New(t)

			fns := []title.OptionFunc{title.WithWidth(30), title.WithBorderBottom()}
			fns = append(fns, c.fns...)

			s := color.ClearTag(title.New("Deploy", fns...).Render())
			lines := strings.Split(s, "\n")

			is.Eq(30, strutil.TextWidth(lines[0]))
			is.Eq(strutil.TextWidth(lines[0]), strutil.TextWidth(lines[1]))
		})
	}
}

// A centered title one column narrower than the width has no room for both spaces.
func TestTitle_CenterWithoutRoomForPadding(t *testing.T) {
	render := func(text string) string {
		return color.ClearTag(title.New(text, title.WithWidth(10), title.WithAlignCenter()).Render())
	}

	assert.Eq(t, "= abcdef =", render("abcdef"))
	assert.Eq(t, " abcdefgh ", render("abcdefgh"))
	assert.Eq(t, "abcdefghi", render("abcdefghi"))
	assert.Eq(t, "abcdefghij", render("abcdefghij"))
}

// Color tags are not visible, so they must not count in the width.
func TestTitle_ColorTags(t *testing.T) {
	render := func(fns ...title.OptionFunc) string {
		fns = append(fns, title.WithWidth(20))
		return color.ClearTag(title.New("<red>Deploy</>", fns...).Render())
	}

	assert.Eq(t, "= Deploy ===========", render())
	assert.Eq(t, "====== Deploy ======", render(title.WithAlignCenter()))
	assert.Eq(t, "=========== Deploy =", render(title.WithAlignRight()))
}
