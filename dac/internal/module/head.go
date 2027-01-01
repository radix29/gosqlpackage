package module

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrSyntax marks the text of a module that Parse does not understand.
var ErrSyntax = errors.New("the head of the module is not understood")

// Kind is what a module is.
type Kind uint8

const (
	View Kind = iota + 1
	Procedure
	ScalarFunction
	InlineFunction
	TableFunction // of more than one statement
	Trigger       // on a table or a view
	DatabaseTrigger
	Rule    // of CREATE RULE
	Default // of CREATE DEFAULT
)

// Head is what the CREATE statement of a module says before its body.
type Head struct {
	Kind   Kind
	Name   Name
	Number int // of a numbered procedure, the 2 of dbo.P;2; 0 without one

	Parameters []Parameter
	Options    Options
	Columns    []string // the names that a view gives its columns

	Returns string // the type of a scalar function's result, as written
	// Variable and Table are the table that a TableFunction returns.
	Variable    string
	Table       []Column
	Constraints []Constraint // of that table, in the order of the text

	On                Name     // the table or view of a Trigger
	Timing            Timing   // of a trigger
	Events            []string // of a trigger, in upper case
	NotForReplication bool     // of a trigger
	ForReplication    bool     // of a procedure

	Expression string // of a Rule or a Default, without a semicolon or a comment behind it

	// Text is the statement without the white space at its end, which Microsoft's
	// packages leave out. Its first Body bytes are the head, those from Foot on what
	// follows the query of a View or an InlineFunction: a semicolon, WITH CHECK OPTION.
	Text       string
	Body, Foot int
	Create     int // where the statement begins, behind comments and white space
	// CheckOption is whether the foot of a view has WITH CHECK OPTION.
	CheckOption bool
}

// Parts gives the three parts of the text, as HeaderContents, BodyScript or
// QueryScript, and FooterContents have them.
func (h *Head) Parts() (head, body, foot string) {
	return h.Text[:h.Body], h.Text[h.Body:h.Foot], h.Text[h.Foot:]
}

// Name is the name of a module or of a trigger's table as the text has it. It is not the
// present one if the object was renamed or moved. Parts that are not there are empty; only
// a trigger's table can have a Database, which is the trigger's own.
type Name struct {
	Database, Schema, Object Part
}

// Part is one part of a name, without its quotes, and where in the text it is, with them.
type Part struct {
	Text       string
	Start, End int
}

// Parameter is a parameter of a procedure or function. Type and Default are as written;
// Default is empty for a parameter without one, that of NULL is not.
type Parameter struct {
	Name, Type, Default string
	Output, ReadOnly    bool
	Varying             bool // of a cursor
	NotNull             bool // in a natively compiled module
}

// Options is the WITH clause.
type Options struct {
	Encryption, SchemaBinding, NativeCompilation bool
	Recompile                                    bool // of a procedure
	ViewMetadata                                 bool // of a view
	ReturnsNullOnNullInput                       bool // of a function
	Inline                                       *bool
	ExecuteAs                                    ExecuteAs
	User                                         string // of ExecuteAsUser
}

// ExecuteAs is the EXECUTE AS clause.
type ExecuteAs uint8

const (
	ExecuteAsNone ExecuteAs = iota // no clause, the same as CALLER
	ExecuteAsCaller
	ExecuteAsSelf
	ExecuteAsOwner
	ExecuteAsUser
)

// Timing is when a trigger fires, in the word that its author took: FOR and AFTER are
// the same, but a package tells them apart.
type Timing uint8

const (
	For Timing = iota + 1
	After
	InsteadOf
)

// Column is a column of a returned table. Expression is that of a computed column, as
// written, else empty; the catalog has the column, but not this.
type Column struct {
	Name, Expression string
}

// Constraint is a constraint of a returned table. The catalog has the expression as the
// server writes it, a package as the author did.
type Constraint struct {
	Kind       ConstraintKind
	Column     string // empty for one that is not part of a column
	Expression string // of a check, without its parentheses, or a default
}

// ConstraintKind is the kind of a [Constraint].
type ConstraintKind uint8

const (
	DefaultConstraint ConstraintKind = iota + 1
	CheckConstraint
	PrimaryKey
	Unique
)

// parser reads the tokens of one text. An error stops it through panic.
type parser struct {
	text   string
	tokens []token
	i      int
}

// syntaxError says where, and what was expected, but does not repeat the text.
type syntaxError struct {
	line, column int
	want         string
}

func (e *syntaxError) Error() string {
	return fmt.Sprintf("%v: line %d, column %d: expected %s", ErrSyntax, e.line, e.column, e.want)
}

func (e *syntaxError) Unwrap() error { return ErrSyntax }

// Parse reads the text of a module, as sys.sql_modules has it. What it does not know is
// an error, ErrSyntax.
func Parse(text string) (h *Head, err error) {
	text = strings.TrimRightFunc(text, isSpace)
	p := &parser{text: text}
	var ok bool
	if p.tokens, ok = tokens(text); !ok {
		return nil, fmt.Errorf("%w: a comment or something in quotes has no end", ErrSyntax)
	}
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(*syntaxError)
			if !ok {
				panic(r)
			}
			h, err = nil, e
		}
	}()
	h = &Head{Text: text, Foot: len(text)}
	p.module(h)
	return h, nil
}

func (p *parser) peek() token { return p.at(0) }

func (p *parser) at(n int) token {
	if p.i+n < len(p.tokens) {
		return p.tokens[p.i+n]
	}
	return token{start: len(p.text), end: len(p.text)}
}

// last is where the token before the present one ends.
func (p *parser) last() int { return p.tokens[p.i-1].end }

func (p *parser) fail(want string) {
	before := p.text[:p.peek().start]
	line := strings.LastIndexByte(before, '\n') + 1
	panic(&syntaxError{line: strings.Count(before, "\n") + 1, column: len([]rune(before[line:])) + 1, want: want})
}

// accept skips the words if they are next, all of them.
func (p *parser) accept(words ...string) bool {
	for i, w := range words {
		if !p.at(i).is(w) {
			return false
		}
	}
	p.i += len(words)
	return true
}

func (p *parser) expect(words ...string) {
	if !p.accept(words...) {
		p.fail(strings.Join(words, " "))
	}
}

func (p *parser) take(kind tokenKind, want string) token {
	t := p.peek()
	if t.kind != kind {
		p.fail(want)
	}
	p.i++
	return t
}

// skipParens skips a pair of parentheses with all that is in it, if one is next.
func (p *parser) skipParens() {
	if !p.peek().is("(") {
		return
	}
	for depth := 0; ; p.i++ {
		switch t := p.peek(); {
		case t.kind == tokenEnd:
			p.fail(")")
		case t.is("("):
			depth++
		case t.is(")"):
			if depth--; depth == 0 {
				p.i++
				return
			}
		}
	}
}

func (p *parser) module(h *Head) {
	h.Create = p.peek().start
	// The server stores ALTER as CREATE and blanks out OR ALTER, but system modules and
	// packages built from projects may have them.
	if !p.accept("CREATE", "OR", "ALTER") && !p.accept("ALTER") {
		p.expect("CREATE")
	}
	switch {
	case p.accept("VIEW"):
		h.Kind = View
		p.view(h)
	case p.accept("PROCEDURE"), p.accept("PROC"):
		h.Kind = Procedure
		p.procedure(h)
	case p.accept("FUNCTION"):
		p.function(h)
	case p.accept("TRIGGER"):
		p.trigger(h)
	case p.accept("RULE"):
		h.Kind = Rule
		p.bound(h)
	case p.accept("DEFAULT"):
		h.Kind = Default
		p.bound(h)
	default:
		p.fail("VIEW, PROCEDURE, FUNCTION, TRIGGER, RULE or DEFAULT")
	}
}

func (p *parser) part() Part {
	t := p.peek()
	if t.kind != tokenWord && t.kind != tokenQuoted {
		p.fail("a name")
	}
	p.i++
	return Part{Text: t.text, Start: t.start, End: t.end}
}

func (p *parser) name() Name {
	n := Name{Object: p.part()}
	if p.accept(".") {
		n = Name{Schema: n.Object, Object: p.part()}
	}
	return n
}

// parent is the name of a trigger's table: t, s.t, db.s.t or db..t.
func (p *parser) parent() Name {
	first := p.part()
	if p.accept(".", ".") {
		return Name{Database: first, Object: p.part()}
	}
	if !p.accept(".") {
		return Name{Object: first}
	}
	second := p.part()
	if !p.accept(".") {
		return Name{Schema: first, Object: second}
	}
	return Name{Database: first, Schema: second, Object: p.part()}
}

// bound reads a rule or a default, which is all head but for its expression.
func (p *parser) bound(h *Head) {
	h.Name = p.name()
	p.expect("AS")
	h.Body = p.last()
	first, end := p.i, len(p.tokens)
	for end > first && p.tokens[end-1].is(";") {
		end--
	}
	if end == first {
		p.fail("an expression")
	}
	h.Expression = p.text[p.tokens[first].start:p.tokens[end-1].end]
}

func (p *parser) view(h *Head) {
	h.Name = p.name()
	if p.accept("(") {
		for more := true; more; more = p.accept(",") {
			h.Columns = append(h.Columns, p.part().Text)
		}
		p.expect(")")
	}
	p.options(h)
	p.expect("AS")
	h.Body = p.last()
	p.foot(h)
}

func (p *parser) procedure(h *Head) {
	h.Name = p.name()
	if p.accept(";") {
		n, err := strconv.Atoi(p.take(tokenNumber, "the number of the procedure").text)
		if err != nil {
			p.i--
			p.fail("the number of the procedure")
		}
		h.Number = n
	}
	parens := p.accept("(")
	if parens || p.isVariable() {
		p.parameters(h)
	}
	if parens {
		p.expect(")")
	}
	p.options(h)
	h.ForReplication = p.accept("FOR", "REPLICATION")
	p.expect("AS")
	h.Body = p.last()
}

func (p *parser) function(h *Head) {
	h.Name = p.name()
	p.expect("(")
	if !p.peek().is(")") {
		p.parameters(h)
	}
	p.expect(")")
	p.expect("RETURNS")
	switch {
	case p.isVariable():
		h.Kind = TableFunction
		h.Variable = p.take(tokenWord, "a variable").text
		p.expect("TABLE")
		p.table(h)
	case p.accept("TABLE"):
		h.Kind = InlineFunction
	default:
		h.Kind = ScalarFunction
		h.Returns = p.dataType()
	}
	p.options(h)
	p.accept("AS") // may be left out
	if h.Kind == InlineFunction {
		p.expect("RETURN") // of the head, in a package
		h.Body = p.last()
		p.foot(h)
		return
	}
	h.Body = p.last()
	if !p.peek().is("BEGIN") { // EXTERNAL of a CLR function, among others
		p.fail("BEGIN")
	}
}

func (p *parser) trigger(h *Head) {
	h.Name = p.name()
	p.expect("ON")
	h.Kind = Trigger
	if p.accept("DATABASE") {
		h.Kind = DatabaseTrigger
	} else {
		h.On = p.parent()
	}
	p.options(h)
	switch {
	case p.accept("FOR"):
		h.Timing = For
	case p.accept("AFTER"):
		h.Timing = After
	case h.Kind == Trigger && p.accept("INSTEAD", "OF"):
		h.Timing = InsteadOf
	default:
		p.fail("FOR, AFTER or INSTEAD OF")
	}
	for more := true; more; more = p.accept(",") {
		if h.Kind == Trigger && !p.peek().isAny("INSERT", "UPDATE", "DELETE") {
			p.fail("INSERT, UPDATE or DELETE")
		}
		h.Events = append(h.Events, strings.ToUpper(p.take(tokenWord, "an event").text))
	}
	h.NotForReplication = p.accept("NOT", "FOR", "REPLICATION")
	p.expect("AS")
	h.Body = p.last()
}

// options reads the WITH clause, if there is one.
func (p *parser) options(h *Head) {
	if !p.accept("WITH") {
		return
	}
	o := &h.Options
	for more := true; more; more = p.accept(",") {
		switch {
		case p.accept("ENCRYPTION"):
			o.Encryption = true
		case p.accept("SCHEMABINDING"):
			o.SchemaBinding = true
		case p.accept("NATIVE_COMPILATION"):
			o.NativeCompilation = true
		case p.accept("RECOMPILE"):
			o.Recompile = true
		case p.accept("VIEW_METADATA"):
			o.ViewMetadata = true
		case p.accept("RETURNS", "NULL", "ON", "NULL", "INPUT"):
			o.ReturnsNullOnNullInput = true
		case p.accept("CALLED", "ON", "NULL", "INPUT"):
		case p.accept("INLINE", "=", "ON"):
			o.Inline = new(true)
		case p.accept("INLINE", "=", "OFF"):
			o.Inline = new(false)
		case p.accept("EXECUTE", "AS"), p.accept("EXEC", "AS"):
			p.executeAs(o)
		default:
			p.fail("an option of a module")
		}
	}
}

func (p *parser) executeAs(o *Options) {
	switch {
	case p.accept("CALLER"):
		o.ExecuteAs = ExecuteAsCaller
	case p.accept("SELF"):
		o.ExecuteAs = ExecuteAsSelf
	case p.accept("OWNER"):
		o.ExecuteAs = ExecuteAsOwner
	default:
		o.ExecuteAs = ExecuteAsUser
		s := strings.TrimLeft(p.take(tokenLiteral, "CALLER, SELF, OWNER or a user").text, "Nn")
		o.User = strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
}

func (p *parser) isVariable() bool {
	t := p.peek()
	return t.kind == tokenWord && t.text[0] == '@'
}

func (p *parser) parameters(h *Head) {
	for more := true; more; more = p.accept(",") {
		if !p.isVariable() {
			p.fail("a parameter")
		}
		x := Parameter{Name: p.take(tokenWord, "a parameter").text}
		p.accept("AS")
		x.Type = p.dataType()
		x.Varying = p.accept("VARYING")
		if p.accept("NOT", "NULL") {
			x.NotNull = true
		} else {
			p.accept("NULL")
		}
		if p.accept("=") {
			x.Default = p.value()
		}
		x.Output = p.accept("OUTPUT") || p.accept("OUT")
		x.ReadOnly = p.accept("READONLY")
		h.Parameters = append(h.Parameters, x)
	}
}

// dataType reads a type and gives it as written. The names of more than one word are
// those of the SQL standard.
func (p *parser) dataType() string {
	start := p.peek().start
	switch {
	case p.accept("DOUBLE", "PRECISION"), p.accept("NATIONAL", "TEXT"):
	case p.accept("NATIONAL", "CHARACTER"), p.accept("NATIONAL", "CHAR"),
		p.accept("CHARACTER"), p.accept("CHAR"), p.accept("NCHARACTER"), p.accept("NCHAR"), p.accept("BINARY"):
		p.accept("VARYING")
	default:
		p.name()
	}
	p.skipParens()
	return p.text[start:p.last()]
}

// value reads the default of a parameter: a constant, a word that stands for a string,
// a global variable, or an ODBC escape such as {d '2024-01-02'}.
func (p *parser) value() string {
	start := p.peek().start
	if p.accept("{") {
		for !p.accept("}") {
			if p.peek().kind == tokenEnd {
				p.fail("}")
			}
			p.i++
		}
		return p.text[start:p.last()]
	}
	sign := func() bool { return p.accept("-") || p.accept("+") }
	number := sign()
	if t := p.peek(); t.kind == tokenSymbol && (t.text == "$" || len(t.text) > 1) { // $1, €1
		p.i++
		sign()
		number = true
	}
	switch t := p.peek(); {
	case t.kind == tokenNumber:
	case !number && (t.kind == tokenWord || t.kind == tokenQuoted || t.kind == tokenLiteral):
	default:
		p.fail("a constant")
	}
	p.i++
	return p.text[start:p.last()]
}

// table reads the columns and constraints of a returned table and skips its indexes.
func (p *parser) table(h *Head) {
	p.expect("(")
	for more := true; more; more = p.accept(",") {
		column := ""
		if !p.peek().isAny("PRIMARY", "UNIQUE", "CHECK", "INDEX") {
			c := Column{Name: p.part().Text}
			column = c.Name
			if p.accept("AS") {
				c.Expression = p.expression()
			}
			h.Table = append(h.Table, c)
		}
		for !p.peek().isAny(",", ")") {
			p.constraint(h, column)
		}
	}
	p.expect(")")
}

// constraint reads one, or skips a token that begins none. UNIQUE of an index stands
// behind its name.
func (p *parser) constraint(h *Head, column string) {
	c := Constraint{Column: column}
	switch {
	case p.accept("INDEX"):
		p.part()
		p.accept("UNIQUE")
		return
	case p.accept("PRIMARY", "KEY"):
		c.Kind = PrimaryKey
	case p.accept("UNIQUE"):
		c.Kind = Unique
	case p.accept("CHECK"):
		c.Kind = CheckConstraint
		p.accept("NOT", "FOR", "REPLICATION")
		first := p.i + 1
		if !p.peek().is("(") {
			p.fail("(")
		}
		if p.skipParens(); p.i-1 == first {
			p.fail("an expression")
		}
		c.Expression = p.text[p.tokens[first].start:p.tokens[p.i-2].end]
	case p.accept("DEFAULT"):
		c.Kind = DefaultConstraint
		c.Expression = p.defaultExpression()
	default:
		p.skipOne(")")
		return
	}
	h.Constraints = append(h.Constraints, c)
}

// defaultExpression reads that of a DEFAULT, which ends where an operator would have to
// be. A collation is part of it.
func (p *parser) defaultExpression() string {
	start, first, cases := p.peek().start, p.i, 0
	for !p.peek().isAny(",", ")") {
		t := p.peek()
		if t.kind == tokenWord && cases == 0 && p.i > first && p.operandBefore() && !p.accept("COLLATE") {
			break
		}
		if t.is("CASE") {
			cases++
		} else if t.is("END") {
			cases--
		}
		p.skipOne(")")
	}
	if p.i == first {
		p.fail("an expression")
	}
	return p.text[start:p.last()]
}

// skipOne skips a token, or a whole pair of parentheses.
func (p *parser) skipOne(want string) {
	switch {
	case p.peek().kind == tokenEnd:
		p.fail(want)
	case p.peek().is("("):
		p.skipParens()
	default:
		p.i++
	}
}

// expression reads that of a computed column, up to what can follow it. PERSISTED is
// not reserved, so it can also be a column in the expression: it ends the expression
// where an operator would have to be, outside CASE.
func (p *parser) expression() string {
	start, first, cases := p.peek().start, p.i, 0
	for {
		t := p.peek()
		if t.isAny(",", ")", "PRIMARY", "UNIQUE", "CHECK") ||
			t.is("PERSISTED") && cases == 0 && p.i > first && p.operandBefore() {
			break
		}
		if t.is("CASE") {
			cases++
		} else if t.is("END") {
			cases--
		}
		p.skipOne(")")
	}
	if p.i == first {
		p.fail("an expression")
	}
	return p.text[start:p.last()]
}

// operandBefore tells whether the token before is the end of an operand. Of the
// symbols, only ) and } are.
func (p *parser) operandBefore() bool {
	t := p.tokens[p.i-1]
	return t.kind != tokenSymbol || t.isAny(")", "}")
}

// foot finds what follows a query at its end: semicolons, and WITH CHECK OPTION before
// them. A comment at the end belongs to the foot only if there is one before it.
func (p *parser) foot(h *Head) {
	first, end := p.i, len(p.tokens)
	for end > first && p.tokens[end-1].is(";") {
		end--
	}
	if h.Kind == View && end-3 >= first && p.tokens[end-3].is("WITH") && p.tokens[end-2].is("CHECK") && p.tokens[end-1].is("OPTION") {
		end -= 3
		h.CheckOption = true
	}
	if end == first {
		p.fail("a query")
	}
	if end < len(p.tokens) {
		h.Foot = p.tokens[end].start
	}
	p.i = end
}

// Alter is the text of a module as the statement that alters it: its CREATE is an ALTER. What is before
// that, such as comments, stays.
func Alter(text string) (string, error) {
	p := &parser{text: text}
	var ok bool
	if p.tokens, ok = tokens(text); !ok {
		return "", fmt.Errorf("%w: a comment or something in quotes has no end", ErrSyntax)
	}
	start := p.peek().start
	switch {
	case p.accept("ALTER"):
		return text, nil
	case p.accept("CREATE", "OR", "ALTER"), p.accept("CREATE"):
		return text[:start] + "ALTER" + text[p.last():], nil
	}
	return "", fmt.Errorf("%w: it does not begin with CREATE", ErrSyntax)
}
