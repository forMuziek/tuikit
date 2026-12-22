package widget

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// Syntax classes a highlighted character can have. Only attributes and the
// terminal's 16 palette colours, so the theme decides how they look.
const (
	SynPlain uint8 = iota
	SynComment
	SynKeyword
	SynString
	SynNumber
	SynFunction
	SynType
)

var synStyles = map[uint8]lipgloss.Style{
	SynPlain:    lipgloss.NewStyle(),
	SynComment:  lipgloss.NewStyle().Faint(true).Italic(true),
	SynKeyword:  lipgloss.NewStyle().Foreground(lipgloss.Color("5")).Bold(true),
	SynString:   lipgloss.NewStyle().Foreground(lipgloss.Color("3")),
	SynNumber:   lipgloss.NewStyle().Foreground(lipgloss.Color("6")),
	SynFunction: lipgloss.NewStyle().Foreground(lipgloss.Color("4")),
	SynType:     lipgloss.NewStyle().Foreground(lipgloss.Color("6")),
}

// CodeLine is one line of highlighted text: its characters and each one's
// syntax class.
type CodeLine struct {
	Text  []rune
	Class []uint8
}

func classOf(t chroma.TokenType) uint8 {
	switch {
	case t.InCategory(chroma.Comment):
		return SynComment
	case t == chroma.KeywordType || t == chroma.NameBuiltin || t == chroma.NameClass:
		return SynType
	case t.InCategory(chroma.Keyword):
		return SynKeyword
	// InCategory lumps every literal together (strings, numbers, dates);
	// the subcategory tells them apart.
	case t.InSubCategory(chroma.LiteralString):
		return SynString
	case t.InSubCategory(chroma.LiteralNumber):
		return SynNumber
	case t == chroma.NameFunction || t == chroma.NameFunctionMagic:
		return SynFunction
	}
	return SynPlain
}

// Highlight splits text into lines, each character classed by the language
// the file name says (or, failing that, the text looks like); plain when
// neither tells. Whole files, not lines, so comments and strings spanning
// lines come out right.
func Highlight(name, text string) []CodeLine {
	lexer := lexers.Match(name)
	if lexer == nil {
		lexer = lexers.Analyse(text)
	}
	lines := []CodeLine{{}}
	add := func(s string, class uint8) {
		for _, r := range s {
			if r == '\n' {
				lines = append(lines, CodeLine{})
				continue
			}
			l := &lines[len(lines)-1]
			l.Text = append(l.Text, r)
			l.Class = append(l.Class, class)
		}
	}
	if lexer == nil {
		add(text, SynPlain)
		return lines
	}
	it, err := chroma.Coalesce(lexer).Tokenise(nil, text)
	if err != nil {
		add(text, SynPlain)
		return lines
	}
	for tok := it(); tok != chroma.EOF; tok = it() {
		add(tok.Value, classOf(tok.Type))
	}
	return lines
}

// Mark lays a background over highlighted text: a word added or removed in
// a diff.
type Mark uint8

const (
	MarkNone Mark = iota
	MarkAdded
	MarkRemoved
)

// Diff backgrounds come from the 256-colour palette: the 16 base colours
// have only full-strength green and red, which would drown the code. These
// are palette slots too, never RGB: a dark green and red for a whole line, a
// step brighter for the words that changed in it. The syntax colours stay
// readable on all four.
var (
	lineBackgrounds = map[Mark]string{MarkAdded: "22", MarkRemoved: "52"}
	wordBackgrounds = map[Mark]string{MarkAdded: "28", MarkRemoved: "88"}
)

// LineFill is the escape that starts a line background, for filling the rest
// of a row with it; empty for MarkNone.
func LineFill(m Mark) string {
	if c, ok := lineBackgrounds[m]; ok {
		return "\x1b[48;5;" + c + "m"
	}
	return ""
}

// LineStyle is a whole line's background, for text drawn beside the code.
func LineStyle(m Mark) lipgloss.Style {
	if c, ok := lineBackgrounds[m]; ok {
		return lipgloss.NewStyle().Background(lipgloss.Color(c))
	}
	return lipgloss.NewStyle()
}

// Render draws a highlighted line, tabs as four spaces, faint all over when
// dim. line shades the whole line (an added or removed line of a diff);
// marks, when given, has a Mark per character, and marked characters get a
// brighter background over their syntax colour, so a change stands out.
func (l CodeLine) Render(marks []Mark, line Mark, dim bool) string {
	var b strings.Builder
	for i := 0; i < len(l.Text); {
		class, mark := l.Class[i], MarkNone
		if i < len(marks) {
			mark = marks[i]
		}
		j := i
		for j < len(l.Text) && l.Class[j] == class && (j >= len(marks) && mark == MarkNone || j < len(marks) && marks[j] == mark) {
			j++
		}
		text := strings.ReplaceAll(string(l.Text[i:j]), "\t", "    ")
		st := synStyles[class]
		if c, ok := lineBackgrounds[line]; ok {
			st = st.Background(lipgloss.Color(c))
		}
		if c, ok := wordBackgrounds[mark]; ok {
			st = st.Background(lipgloss.Color(c))
		}
		if dim {
			st = st.Faint(true)
		}
		b.WriteString(st.Render(text))
		i = j
	}
	return b.String()
}

// Span draws characters from..to of a highlighted line as they are, tabs
// included: for an editor, whose columns count characters.
func (l CodeLine) Span(from, to int) string {
	to = min(to, len(l.Text))
	var b strings.Builder
	for i := from; i < to; {
		j := i
		for j < to && l.Class[j] == l.Class[i] {
			j++
		}
		b.WriteString(synStyles[l.Class[i]].Render(string(l.Text[i:j])))
		i = j
	}
	return b.String()
}
