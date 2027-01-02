package site

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html/template"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"text/template/parse"

	"gotail.org/core/page"
	"gotail.org/internal/inside"
)

// What is empty is nothing, and so is everything that a template asks of it. An optional field that is empty is nil, and so is a page
// that is not online. Go's templates print "<nil>" for that, and end with an error when something is asked of it. So every template is
// changed after it was read:
//
//	{{.Subtitle}}                {{.Subtitle | _gotail_shown}}
//	{{.Intro.HTML}}              {{(_gotail_asked "HTML" .Intro).HTML}}
//	{{.Date.Before .Until}}      {{_gotail_called "Before" .Date .Until}}
//	{{if eq .Tone "calm"}}       {{if eq (_gotail_plain .Tone) "calm"}}
//	{{if .IsLoud}}               {{if .IsLoud | _gotail_switch}}
//	{{template "card" .Parent}}  {{template "card" .Parent | _gotail_handed $}}
//
// How functions get along with nothing is in funcs. And {{$}} is a showing, so that {{.Author.HTML}} knows who visits the page. What the
// template is about is in a variable then, and {{.}} is something else only in {{with}} and {{range}}:
//
//	{{$.Title}}                  {{$gotail_dot := $.GotailData}}{{$gotail_dot.Title}}
//	{{.Author.HTML}}             {{(_gotail_asked $ "HTML" $gotail_dot.Author).HTML}}
const (
	shown   = "_gotail_shown"
	asked   = "_gotail_asked"
	called  = "_gotail_called"
	handed  = "_gotail_handed"
	plain   = "_gotail_plain"
	onOff   = "_gotail_switch"
	literal = "_gotail_literal"
)

// empties is for the templates of one set. In that of a block, {{.}} is a map, and a name that it does not have is an error.
type empties struct {
	project template.FuncMap
	isBlock bool
	tree    *parse.Tree      // see in
	chain   *parse.ChainNode // {{(.).X}} in tree
	dot     *variable
	root    *variable
	dollar  *parse.VariableNode // {{$}}
	isInner bool                // {{.}} is not what the template got: it stands in a {{with}} or {{range}}
}

// variable is what a template got. There is one for {{.}} and one for {{$}}, or an error could not say what stands in the file.
type variable struct {
	set    parse.Node // {{$gotail_dot := $.GotailData}}
	node   *parse.VariableNode
	isUsed bool
}

// showing is what every template gets in place of its data.
type showing struct {
	ctx  context.Context // of the visitor, and of what the template belongs to
	data reflect.Value
}

func (s *showing) GotailData() reflect.Value { return s.data }

// adapt changes a template of file, whose whole text is given.
func (e empties) adapt(t *parse.Tree, file, text string) {
	e = e.in(file, text)
	e.change(t.Root)
	for _, v := range []*variable{e.root, e.dot} {
		if v.isUsed {
			t.Root.Nodes = slices.Insert(t.Root.Nodes, 0, v.set)
		}
	}
}

// in is e for the templates in file. When something goes wrong at a node that change has made, Go looks up the line in the text of the
// node's tree, and would panic without one. Only the parser can give it to a node, so ours are copies out of a text with the same lines.
func (e empties) in(file, text string) empties {
	blank := []byte(text)
	for i, b := range blank {
		if b != '\n' {
			blank[i] = ' '
		}
	}
	const added = "{{(.).X}}{{$gotail_dot := $.GotailData}}{{$gotail_root := $.GotailData}}{{$gotail_dot}}{{$gotail_root}}{{$}}"
	trees, err := parse.Parse(file, string(blank)+added, "", "")
	if err != nil {
		panic(err) // nothing in it can be wrong
	}
	e.tree = trees[file]
	nodes := e.tree.Root.Nodes[len(e.tree.Root.Nodes)-6:]
	first := func(i int) parse.Node { return nodes[i].(*parse.ActionNode).Pipe.Cmds[0].Args[0] }
	e.chain = first(0).(*parse.ChainNode)
	e.dot = &variable{set: nodes[1], node: first(3).(*parse.VariableNode)}
	e.root = &variable{set: nodes[2], node: first(4).(*parse.VariableNode)}
	e.dollar = first(5).(*parse.VariableNode)
	return e
}

// funcs are the functions of the project, and those of Go that would not take nil.
func (e empties) funcs() template.FuncMap {
	all := template.FuncMap{
		"len":     count,
		"print":   func(args ...any) string { return fmt.Sprint(printable(args)...) },
		"printf":  func(format string, args ...any) string { return fmt.Sprintf(format, printable(args)...) },
		"println": func(args ...any) string { return fmt.Sprintln(printable(args)...) },
		"js":      func(args ...any) string { return template.JSEscaper(printable(args)...) },
		"lt":      ordered(func(order int) bool { return order < 0 }),
		"le":      ordered(func(order int) bool { return order <= 0 }),
		"gt":      ordered(func(order int) bool { return order > 0 }),
		"ge":      ordered(func(order int) bool { return order >= 0 }),
	}
	for name, fn := range e.project {
		all[name] = careful(fn)
	}
	all[shown], all[asked], all[called], all[handed], all[plain], all[onOff] = orNothing, e.asked, e.called, handOn, plainOf, switchOf
	all[literal] = func(s string) literalText { return literalText(s) }
	return all
}

func (e empties) change(node parse.Node) {
	inner := e
	inner.isInner = true
	branch := func(b *parse.BranchNode, in empties) { e.changePipe(b.Pipe); in.change(b.List); e.change(b.ElseList) }
	switch n := node.(type) {
	case *parse.ListNode:
		if n != nil {
			for _, child := range n.Nodes {
				e.change(child)
			}
		}
	case *parse.IfNode:
		branch(&n.BranchNode, e)
		n.Pipe.Cmds = append(n.Pipe.Cmds, e.call(n.Pos, onOff))
	case *parse.RangeNode:
		branch(&n.BranchNode, inner)
	case *parse.WithNode:
		branch(&n.BranchNode, inner)
		n.Pipe.Cmds = append(n.Pipe.Cmds, e.call(n.Pos, onOff))
	case *parse.TemplateNode:
		hand := e.call(n.Pos, handed, at(e.dollar, n.Pos))
		if n.Pipe == nil {
			n.Pipe = e.pipeOf(hand)
			return
		}
		e.changePipe(n.Pipe)
		n.Pipe.Cmds = append(n.Pipe.Cmds, hand)
	case *parse.ActionNode:
		e.changePipe(n.Pipe)
		if len(n.Pipe.Decl) == 0 {
			n.Pipe.Cmds = e.printed(n.Pipe.Cmds)
		}
	}
}

// printed adds shown to the steps of {{...}}, before html and urlquery, which html/template wants to be the last.
func (e empties) printed(cmds []*parse.CommandNode) []*parse.CommandNode {
	last := len(cmds) - 1
	if name := function(cmds[last]); name != "html" && name != "urlquery" {
		return append(cmds, e.call(cmds[last].Pos, shown))
	}
	for i, arg := range cmds[last].Args[1:] {
		cmds[last].Args[i+1] = e.pipeOf(e.call(arg.Position(), shown, arg))
	}
	if last > 0 {
		cmds = slices.Insert(cmds, last, e.call(cmds[last].Pos, shown))
	}
	return cmds
}

func (e empties) changePipe(pipe *parse.PipeNode) {
	if pipe == nil {
		return
	}
	for _, v := range pipe.Decl {
		if v.Ident[0] == "$" { // {{$ = .Parent}}
			v.Ident[0], e.root.isUsed = e.root.node.Ident[0], true
		}
	}
	var compared []int
	for i, cmd := range pipe.Cmds {
		name, change := function(cmd), e.changeArg
		cmd.Args[0] = e.changeArg(cmd.Args[0])
		if on, name := e.methodOf(cmd.Args[0]); name != "" && (i > 0 || slices.ContainsFunc(cmd.Args[1:], mayBeEmpty)) {
			args := []parse.Node{text(cmd.Pos, name), on}
			for _, arg := range cmd.Args[1:] {
				args = append(args, e.given(arg))
			}
			pipe.Cmds[i] = e.call(cmd.Args[0].Position(), called, args...)
			continue
		}
		if _, isOwn := e.project[name]; isOwn {
			change = e.given
		} else if name == "and" || name == "or" || name == "not" {
			change = func(arg parse.Node) parse.Node {
				if arg = e.changeArg(arg); !mayBeEmpty(arg) {
					return arg
				}
				return e.pipeOf(e.call(arg.Position(), onOff, arg))
			}
		} else if name == "eq" || name == "ne" {
			change = func(arg parse.Node) parse.Node {
				if arg = e.changeArg(arg); !mayBeEmpty(arg) {
					return arg
				}
				return e.pipeOf(e.call(arg.Position(), plain, arg))
			}
			compared = append(compared, i)
		}
		for i, arg := range cmd.Args[1:] {
			cmd.Args[i+1] = change(arg)
		}
	}
	for n, i := range compared {
		if i > 0 { // what comes through the pipe is compared as well
			pipe.Cmds = slices.Insert(pipe.Cmds, i+n, e.call(pipe.Cmds[i+n].Pos, plain))
		}
	}
}

// given is changeArg for a function or a method of the project. A text that stands in the template can be of any type that is one.
func (e empties) given(arg parse.Node) parse.Node {
	if constant, ok := arg.(*parse.StringNode); ok {
		return e.pipeOf(e.call(constant.Pos, literal, constant))
	}
	return e.changeArg(arg)
}

// methodOf returns "Before" of what changeArg has made of {{.Date.Before .Until}}, and what it is asked of.
func (e empties) methodOf(first parse.Node) (on parse.Node, name string) {
	switch n := first.(type) {
	case *parse.FieldNode: // the only one, see first
		return e.plainDot(n.Pos), n.Ident[0]
	case *parse.VariableNode:
		if len(n.Ident) == 2 {
			return at(n, n.Pos), n.Ident[1]
		}
	case *parse.ChainNode:
		return n.Node.(*parse.PipeNode).Cmds[0].Args[3], n.Field[0]
	}
	return nil, ""
}

// mayBeEmpty is false for what stands in the template itself, such as "2 January".
func mayBeEmpty(arg parse.Node) bool {
	switch arg.Type() {
	case parse.NodeString, parse.NodeNumber, parse.NodeBool, parse.NodeNil:
		return false
	}
	return true
}

// changeArg changes every step of {{.Author.Get.Name}}. A page or its context is not empty, so the first one only matters when {{.}} may be
// a reference itself.
func (e empties) changeArg(arg parse.Node) parse.Node {
	on := arg // what names[0] is asked of
	var names []string
	switch n := arg.(type) {
	case *parse.PipeNode:
		e.changePipe(n)
	case *parse.DotNode:
		on = e.what(n.Pos)
	case *parse.FieldNode:
		on, names = e.what(n.Pos), n.Ident
		if first, isVariable := on.(*parse.VariableNode); !e.isBlock && !isOfReference(names[0]) {
			if names = names[1:]; isVariable {
				first.Ident = append(first.Ident, n.Ident[0])
			} else {
				field := n.Copy().(*parse.FieldNode)
				field.Ident = field.Ident[:1]
				on = field
			}
		}
	case *parse.VariableNode:
		if on, names = at(n, n.Pos), n.Ident[1:]; n.Ident[0] == "$" {
			e.root.isUsed = true
			on = at(e.root.node, n.Pos)
		}
	case *parse.ChainNode:
		on, names = e.changeArg(n.Node), n.Field
	}
	for _, name := range names {
		pos, chain := on.Position(), e.chain.Copy().(*parse.ChainNode)
		chain.Pos, chain.Node, chain.Field = pos, e.pipeOf(e.call(pos, asked, at(e.dollar, pos), text(pos, name), on)), []string{name}
		on = chain
	}
	return on
}

// what is {{.}} in the place that e is for.
func (e empties) what(pos parse.Pos) parse.Node {
	if e.isInner {
		return e.plainDot(pos)
	}
	e.dot.isUsed = true
	return at(e.dot.node, pos)
}

func (e empties) plainDot(pos parse.Pos) parse.Node {
	dot := e.chain.Node.(*parse.PipeNode).Cmds[0].Args[0].Copy().(*parse.DotNode)
	dot.Pos = pos
	return dot
}

// at is v without its fields, in another place.
func at(v *parse.VariableNode, pos parse.Pos) *parse.VariableNode {
	v = v.Copy().(*parse.VariableNode)
	v.Pos, v.Ident = pos, v.Ident[:1]
	return v
}

func function(cmd *parse.CommandNode) string {
	if name, ok := cmd.Args[0].(*parse.IdentifierNode); ok {
		return name.Ident
	}
	return ""
}

func (e empties) call(pos parse.Pos, name string, args ...parse.Node) *parse.CommandNode {
	cmd := e.chain.Node.(*parse.PipeNode).Cmds[0].Copy().(*parse.CommandNode)
	cmd.Pos, cmd.Args = pos, append([]parse.Node{parse.NewIdentifier(name).SetPos(pos).SetTree(e.tree)}, args...)
	return cmd
}

func (e empties) pipeOf(cmd *parse.CommandNode) *parse.PipeNode {
	pipe := e.chain.Node.(*parse.PipeNode).CopyPipe()
	pipe.Pos, pipe.Cmds = cmd.Pos, []*parse.CommandNode{cmd}
	return pipe
}

func text(pos parse.Pos, s string) parse.Node {
	return &parse.StringNode{NodeType: parse.NodeString, Pos: pos, Quoted: strconv.Quote(s), Text: s}
}

// nothing prints nothing, also with printf.
type nothing struct{}

func (nothing) String() string               { return "" }
func (nothing) Format(fmt.State, rune)       {}
func (nothing) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

// orNothing is what is printed of v. printf would print the address of an optional number. A block in a field is what {{.}} is in a template
// of its own, or HTML would be printed as a text.
func orNothing(v any) any {
	p := reflect.ValueOf(v)
	if v == nil || p.Kind() == reflect.Pointer && p.IsNil() {
		return nothing{}
	}
	if block, ok := v.(interface {
		TemplateData(ctx context.Context) (any, error)
	}); ok {
		if data, err := block.TemplateData(context.Background()); err == nil {
			return data
		}
	}
	if p.Kind() == reflect.Pointer && isPlain(p.Type().Elem()) {
		one := p.Elem().Interface()
		_, hasName := one.(fmt.Stringer)
		if _, ok := v.(fmt.Stringer); hasName || !ok { // or only the pointer has a name
			return one
		}
	}
	return v
}

// plainOf is what an optional text, number or switch points at, or an invalid value when it is empty. Go would compare the pointer.
func plainOf(v reflect.Value) reflect.Value {
	if v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	if v.Kind() == reflect.Pointer && isPlain(v.Type().Elem()) {
		v = v.Elem()
	}
	if v.IsValid() && v.Type() == reflect.TypeFor[nothing]() {
		return reflect.Value{}
	}
	return v
}

// switchOf is what an optional switch says. Go would take any that somebody has saved for on.
func switchOf(v reflect.Value) reflect.Value {
	at := v
	if at.Kind() == reflect.Interface {
		at = at.Elem()
	}
	if at.Kind() == reflect.Pointer && at.Type().Elem().Kind() == reflect.Bool && !at.IsNil() {
		return at.Elem()
	}
	return v
}

// ordered is one of lt, le, gt and ge. Nothing is neither more nor less than anything.
func ordered(is func(order int) bool) func(a, b reflect.Value) (bool, error) {
	return func(a, b reflect.Value) (bool, error) {
		a, b = plainOf(a), plainOf(b)
		order := 0
		switch {
		case !a.IsValid() || !b.IsValid():
			return false, nil
		case a.Kind() == reflect.String && b.Kind() == reflect.String:
			order = strings.Compare(a.String(), b.String())
		case a.CanInt() && b.CanInt():
			order = cmp.Compare(a.Int(), b.Int())
		case a.CanUint() && b.CanUint():
			order = cmp.Compare(a.Uint(), b.Uint())
		case a.CanInt() && b.CanUint():
			order = cmp.Or(cmp.Compare(min(a.Int(), 0), 0), cmp.Compare(uint64(max(a.Int(), 0)), b.Uint()))
		case a.CanUint() && b.CanInt():
			order = -cmp.Or(cmp.Compare(min(b.Int(), 0), 0), cmp.Compare(uint64(max(b.Int(), 0)), a.Uint()))
		case a.CanFloat() && b.CanFloat():
			order = cmp.Compare(a.Float(), b.Float())
		default:
			return false, fmt.Errorf("incompatible types for comparison: %s and %s", a.Type(), b.Type())
		}
		return is(order), nil
	}
}

// isPlain is true for texts, numbers and switches.
func isPlain(t reflect.Type) bool {
	return t.Kind() == reflect.String || t.Kind() >= reflect.Bool && t.Kind() <= reflect.Float64
}

func printable(args []any) []any {
	for i, arg := range args {
		args[i] = orNothing(arg)
	}
	return args
}

// handOn is what a partial gets, which has no data for {{template "footer"}}. Whatever is asked of an invalid value is nothing, and it is false.
func handOn(from *showing, data ...reflect.Value) (*showing, error) {
	to := &showing{ctx: from.ctx}
	if handedOn.Add(1)%16 == 0 && inside.Endless() { // looking at the whole stack takes some time
		return to, errors.New("the templates use each other without an end, for example because something is its own parent")
	}
	if len(data) > 0 && !((data[0].Kind() == reflect.Pointer || data[0].Kind() == reflect.Interface) && data[0].IsNil()) {
		to.data = data[0]
	}
	return to, nil
}

var handedOn atomic.Uint32

// asked is what a template asks for name: v, or an invalid value if v is empty. The name has to be right anyway, as far as anybody
// can know. The errors are those of Go, which would name what stands before the wrong name.
func (e empties) asked(from *showing, name string, v reflect.Value) (reflect.Value, error) {
	at := v
	if at.Kind() == reflect.Interface && !at.IsNil() {
		at = at.Elem()
	}
	if !at.IsValid() {
		return v, nil
	}
	if from != nil && isOfReference(name) {
		if ref, ok := at.Interface().(reference); ok && reflect.Indirect(at).Kind() == reflect.Uint { // and not a struct that has one in it
			return reflect.ValueOf(ref.For(from.ctx)), nil
		}
	}
	t := at.Type()
	switch t.Kind() {
	case reflect.Interface: // a page that is not online, or that nobody has chosen
		if isText(noPage.Type(), name) {
			return noPage, nil
		}
		return reflect.Value{}, nil
	case reflect.Map:
		if e.isBlock && t.Key().Kind() == reflect.String && !has(t, name) && !at.MapIndex(reflect.ValueOf(name).Convert(t.Key())).IsValid() {
			return v, fmt.Errorf("map has no entry for key %q", name)
		}
		return v, nil
	case reflect.Pointer:
		t = t.Elem()
	}
	switch {
	case !has(t, name) && !has(reflect.PointerTo(t), name):
		return v, fmt.Errorf("can't evaluate field %s in type %s", name, at.Type())
	case at.Kind() != reflect.Pointer || !at.IsNil() || !has(t, name): // a method of the pointer may know what to do
		return v, nil
	case t.Kind() == reflect.Uint || has(t, "HTML"): // a picture, a document, an entry, a text, blocks: they can be empty themselves
		return reflect.Zero(t), nil
	}
	return reflect.Value{}, nil
}

// reference is a page.Ref or snippet.Ref. It is only an ID, and does not know by itself who asks for the page or the entry.
type reference interface{ For(ctx context.Context) any }

func isOfReference(name string) bool { return name == "HTML" || name == "Get" }

// called calls a method with arguments that may be empty, see careful.
func (e empties) called(name string, v reflect.Value, args ...reflect.Value) (reflect.Value, error) {
	v, err := e.asked(nil, name, v)
	if v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	if err != nil || !v.IsValid() {
		return reflect.Value{}, err
	}
	if v.Kind() != reflect.Pointer && v.CanAddr() {
		v = v.Addr()
	}
	method := v.MethodByName(name)
	if !method.IsValid() {
		return reflect.Value{}, fmt.Errorf("%s has arguments but cannot be invoked as function", name)
	}
	if t := method.Type(); len(args) < t.NumIn() && !t.IsVariadic() || len(args) > t.NumIn() && !t.IsVariadic() || len(args) < t.NumIn()-1 {
		return reflect.Value{}, fmt.Errorf("wrong number of args for %s: want %d got %d", name, t.NumIn(), len(args))
	}
	if n := method.Type().NumOut(); n == 0 || n > 2 || n == 2 && method.Type().Out(1) != reflect.TypeFor[error]() {
		return reflect.Value{}, fmt.Errorf("can't call method/function %q with %d results", name, n)
	}
	out, err := careful(method.Interface()).(func(...reflect.Value) (reflect.Value, error))(args...)
	if err != nil {
		err = fmt.Errorf("error calling %s: %w", name, err)
	}
	return out, err
}

// noPage has an empty text for a template that compares one: {{if ne .page.URL ""}}.
var noPage = reflect.ValueOf(page.OrphanPage{BasePage: page.BasePage{Path: "nowhere"}})

func isText(t reflect.Type, name string) bool {
	if m, ok := t.MethodByName(name); ok {
		return m.Type.NumOut() > 0 && m.Type.Out(0) == reflect.TypeFor[string]()
	}
	f, ok := t.FieldByName(name)
	return ok && f.Type == reflect.TypeFor[string]()
}

// has reports whether t has a field or a method with this name.
func has(t reflect.Type, name string) bool {
	if _, ok := t.MethodByName(name); ok {
		return true
	}
	if t.Kind() != reflect.Struct {
		return false
	}
	_, ok := t.FieldByName(name)
	return ok
}

// count is len, which would not take nothing.
func count(v reflect.Value) (int, error) {
	for v.Kind() == reflect.Interface || v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.Invalid:
		return 0, nil
	case reflect.Array, reflect.Chan, reflect.Map, reflect.Slice, reflect.String:
		return v.Len(), nil
	}
	return 0, fmt.Errorf("len of type %s", v.Type())
}

// literalText stands in the template itself, so it can be of any type that is a text, such as template.HTML.
type literalText string

// careful is a function of the project for templates in which something may be empty. It gets "" for a text, and nil for what can be nil.
// There is no such value of a number or a date, so it is not called then, and gives nothing.
func careful(fn any) any {
	f := reflect.ValueOf(fn)
	if f.Kind() != reflect.Func {
		return fn // Funcs says what is wrong with it
	}
	t, fixed := f.Type(), f.Type().NumIn()
	if t.IsVariadic() {
		fixed--
	}
	return func(args ...reflect.Value) (reflect.Value, error) {
		if len(args) < fixed || len(args) > fixed && !t.IsVariadic() {
			return reflect.Value{}, fmt.Errorf("wrong number of args: want %d got %d", fixed, len(args))
		}
		for i, arg := range args {
			var to reflect.Type
			if i < fixed {
				to = t.In(i)
			} else {
				to = t.In(fixed).Elem()
			}
			fitting, err := fit(arg, to)
			if err != nil || !fitting.IsValid() {
				return reflect.Value{}, err
			}
			args[i] = fitting
		}
		out := f.Call(args)
		if len(out) > 1 && !out[1].IsNil() {
			return out[0], out[1].Interface().(error)
		}
		return out[0], nil
	}
}

// fit makes an argument of v, as Go's templates do. It is invalid if v is empty and there is nothing like that in the type.
func fit(v reflect.Value, to reflect.Type) (reflect.Value, error) {
	if v.IsValid() && v.Type() == reflect.TypeFor[nothing]() {
		v = reflect.Value{}
	}
	if to == reflect.TypeFor[reflect.Value]() {
		return reflect.ValueOf(v), nil
	}
	if v.IsValid() && v.Type() == reflect.TypeFor[literalText]() {
		if to.Kind() == reflect.String {
			return v.Convert(to), nil
		}
		v = reflect.ValueOf(v.String())
	}
	if v.IsValid() && v.Type().AssignableTo(to) {
		return v, nil
	}
	if v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	if !v.IsValid() || v.Kind() == reflect.Pointer && v.IsNil() {
		switch to.Kind() {
		case reflect.String, reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
			return reflect.Zero(to), nil
		}
		return reflect.Value{}, nil
	}
	switch {
	case v.Type().AssignableTo(to):
		return v, nil
	case v.Kind() == reflect.Pointer && v.Type().Elem().AssignableTo(to):
		return v.Elem(), nil
	case v.CanAddr() && reflect.PointerTo(v.Type()).AssignableTo(to):
		return v.Addr(), nil
	case v.Kind() == reflect.Bool && to.Kind() == reflect.Bool:
		return v.Convert(to), nil
	case isNumber(v.Type()) && isNumber(to): // 5 in a template is an int here, and may stand for any number
		if number := v.Convert(to); number.Convert(v.Type()).Equal(v) {
			return number, nil
		}
	}
	return reflect.Value{}, fmt.Errorf("wrong type for value; expected %s; got %s", to, v.Type())
}

func isNumber(t reflect.Type) bool { return t.Kind() >= reflect.Int && t.Kind() <= reflect.Float64 }

var ours = []struct {
	pattern *regexp.Regexp
	written string
}{
	{regexp.MustCompile(`<` + asked + ` "(\w+)" \.>`), "<.$1>"},
	{regexp.MustCompile(`<` + asked + ` "(\w+)" (.*?)>: `), "<$2.$1>: "},
	{regexp.MustCompile(`\(` + asked + ` "\w+" \.\)`), ""},
	{regexp.MustCompile(`\(` + asked + ` "\w+" ((?:[^()]|\([^()]*\))*)\)`), "$1"},
	{regexp.MustCompile(`\(` + literal + ` ("(?:[^"\\]|\\.)*")\)`), "$1"},
	{regexp.MustCompile(called + ` "(\w+)" \.([ >)|])`), ".$1$2"},
	{regexp.MustCompile(called + ` "(\w+)" (\((?:[^()]|\([^()]*\))*\)|[^ >)|]+)`), "$2.$1"},
	{regexp.MustCompile(` \| (` + shown + `|` + handed + `)`), ""},
	{regexp.MustCompile(`<` + handed + `>`), "<{{template}}>"},
	{regexp.MustCompile(`error calling (` + asked + `|` + called + `|` + handed + `): `), ""},
}

// Go makes a copy of a template for each place where one stands, such as inside of <title>, and adds this to its name.
var place = regexp.MustCompile(`\$htmltemplate_\w+`)

var written = strings.NewReplacer(asked+" $ ", asked+" ", handed+" $", handed, "$gotail_dot.", ".", "$gotail_dot", ".", "$gotail_root", "$")

// asWritten is an error of a template that names what stands in the file.
type asWritten struct{ error }

func (e asWritten) Error() string {
	text := written.Replace(place.ReplaceAllString(e.error.Error(), ""))
	for strings.Contains(text, "_gotail_") {
		before := text
		for _, name := range ours {
			text = name.pattern.ReplaceAllString(text, name.written)
		}
		if text == before {
			break
		}
	}
	return text
}

func (e asWritten) Unwrap() error { return e.error }
