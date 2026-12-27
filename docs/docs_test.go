// Package docs holds the tests that keep the sidera-lxd-plugin Manual
// complete (sidera's .specs/sidera-docs.md §4): the manual is AsciiDoc in
// this directory, set as a PDF by aldvs through build.sh.
package docs

import (
	"context"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dihedron/sidera-lxd-plugin/internal/lxd"
	pluginv1 "github.com/dihedron/sidera/pkg/plugin/v1"
	"github.com/dihedron/sidera/pkg/sdk"
)

var update = flag.Bool("update", false, "rewrite the generated parts of the manual")

const referenceFile = "manual/generated/operations.adoc"

// read is the text of a file, with LF line ends: a Windows checkout may turn
// them into CRLF.
func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.FromSlash(name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// chapters is the text of the files that match the pattern.
func chapters(t *testing.T, pattern string) string {
	t.Helper()
	files, err := filepath.Glob(pattern)
	if err != nil || len(files) == 0 {
		t.Fatalf("nothing matches %s: %v", pattern, err)
	}
	var b strings.Builder
	for _, f := range files {
		b.WriteString(read(t, f) + "\n")
	}
	return b.String()
}

// named fails for each name that the text does not hold in backquotes.
func named(t *testing.T, text, where string, names []string) {
	t.Helper()
	if len(names) == 0 {
		t.Fatalf("nothing to look for in %s", where)
	}
	for _, n := range names {
		if !strings.Contains(text, "`"+n+"`") {
			t.Errorf("%s does not name `%s`", where, n)
		}
	}
}

// manifest is the plugin's manifest, as sidera reads it.
func manifest(t *testing.T) *pluginv1.Manifest {
	t.Helper()
	conn, stop, err := sdk.InProcess(lxd.Plugin(), pluginv1.UnimplementedExecutorServer{}, pluginv1.UnimplementedEventsServer{})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	m, err := pluginv1.NewProviderClient(conn).GetManifest(context.Background(), &pluginv1.GetManifestRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// spell is a type as sidera's operation show writes it.
func spell(ty *pluginv1.Type) string {
	kind := strings.ToLower(strings.TrimPrefix(ty.GetKind().String(), "KIND_"))
	switch kind {
	case "list", "optional":
		return kind + "[" + spell(ty.GetElem()) + "]"
	case "map":
		return "map[string, " + spell(ty.GetElem()) + "]"
	case "enum":
		return "enum{" + strings.Join(ty.GetValues(), ", ") + "}"
	case "record":
		fs := make([]string, len(ty.GetRecord().GetFields()))
		for i, f := range ty.GetRecord().GetFields() {
			fs[i] = f.GetName() + ": " + spell(f.GetType())
		}
		return "record{" + strings.Join(fs, ", ") + "}"
	}
	return kind
}

// value is a default as Starlark writes it.
func value(v *pluginv1.Value) string {
	switch x := v.GetKind().(type) {
	case *pluginv1.Value_Bool:
		if x.Bool {
			return "True"
		}
		return "False"
	case *pluginv1.Value_Int:
		return strconv.FormatInt(x.Int, 10)
	case *pluginv1.Value_Float:
		return strconv.FormatFloat(x.Float, 'g', -1, 64)
	case *pluginv1.Value_String_:
		return strconv.Quote(x.String_)
	case *pluginv1.Value_List:
		items := make([]string, len(x.List.GetItems()))
		for i, it := range x.List.GetItems() {
			items[i] = value(it)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case *pluginv1.Value_Map:
		keys := slices.Sorted(func(yield func(string) bool) {
			for k := range x.Map.GetFields() {
				if !yield(k) {
					return
				}
			}
		})
		items := make([]string, len(keys))
		for i, k := range keys {
			items[i] = strconv.Quote(k) + ": " + value(x.Map.GetFields()[k])
		}
		return "{" + strings.Join(items, ", ") + "}"
	}
	return "None"
}

// cell is text for a table cell: a bar ends a cell, and a URL there is an
// example, not a link.
func cell(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", "\\|"), "https://", "\\https://")
}

// lowerFirst is a sentence that goes on after another word.
func lowerFirst(s string) string { return strings.ToLower(s[:1]) + s[1:] }

// table writes the fields of a schema; an input that may be left out, with
// no default, is optional[...], as sidera makes it.
func table(t *testing.T, b *strings.Builder, title, where string, s *pluginv1.Schema, input bool) {
	if len(s.GetFields()) == 0 {
		return
	}
	fmt.Fprintf(b, "\n.%s\n[cols=\"1,3\"]\n|===\n| Name | Type and meaning\n", title)
	for _, f := range s.GetFields() {
		if strings.TrimSpace(f.GetDoc()) == "" {
			t.Errorf("%s: %s has no doc", where, f.GetName())
		}
		ty := spell(f.GetType())
		if input && !f.GetRequired() && f.GetDefault() == nil && f.GetType().GetKind() != pluginv1.Kind_KIND_OPTIONAL {
			ty = "optional[" + ty + "]"
		}
		var notes []string
		if input && f.GetRequired() {
			notes = append(notes, "required")
		}
		if f.GetDefault() != nil {
			notes = append(notes, "default "+value(f.GetDefault()))
		}
		if f.GetKnownAfterApply() {
			notes = append(notes, "known after apply")
		}
		doc := f.GetDoc()
		if len(notes) > 0 {
			doc += " (" + strings.Join(notes, ", ") + ")"
		}
		fmt.Fprintf(b, "\n| `%s`\n| `%s` +\n%s\n", f.GetName(), cell(ty), cell(doc))
	}
	b.WriteString("|===\n")
}

// The reference is what the manifest says today: an operation, a field or
// a doc changed fails this test until "go test ./docs -update" writes the
// reference again, and every field has a doc.
func TestOperationReference(t *testing.T) {
	m := manifest(t)
	ops := m.GetOperations()
	slices.SortFunc(ops, func(a, b *pluginv1.Operation) int {
		return strings.Compare(a.GetNamespace()+"."+a.GetName(), b.GetNamespace()+"."+b.GetName())
	})
	if len(ops) < 15 {
		t.Fatalf("only %d operations in the manifest", len(ops))
	}
	var b strings.Builder
	b.WriteString("// Generated by \"go test ./docs -update\" from the plugin's manifest: do not edit.\n")
	for _, o := range ops {
		name := o.GetNamespace() + "." + o.GetName()
		kind := strings.ToLower(strings.TrimPrefix(o.GetKind().String(), "OPERATION_KIND_"))
		traits := []string{kind}
		if o.GetKind() != pluginv1.OperationKind_OPERATION_KIND_CONNECT {
			switch o.GetEffect() {
			case pluginv1.Effect_EFFECT_READS:
				if traits = append(traits, "reads"); o.GetClaimed() {
					traits = append(traits, "as the author of its command says")
				}
			case pluginv1.Effect_EFFECT_ENSURES:
				traits = append(traits, "ensures")
			default:
				traits = append(traits, "acts: always a change")
			}
		}
		if to := o.GetDefaultTimeout(); to != "" {
			traits = append(traits, "timeout "+to)
		}
		doc := strings.TrimSpace(o.GetDoc())
		if doc == "" {
			t.Errorf("%s has no doc", name)
		}
		doc, example, _ := strings.Cut(doc, "\n\nExample:\n")
		doc, fails, _ := strings.Cut(doc, "\n\nFails:\n")
		summary, more, _ := strings.Cut(doc, "\n\n")
		fmt.Fprintf(&b, "\n=== %s\n\n%s.\n\n_%s._\n", name, cell(strings.TrimSuffix(summary, ".")), strings.Join(traits, ", "))
		if more != "" {
			fmt.Fprintf(&b, "\n%s\n", cell(more))
		}
		table(t, &b, "Arguments", name, o.GetInput(), true)
		table(t, &b, "Output", name, o.GetOutput(), false)
		if fails != "" {
			fmt.Fprintf(&b, "\n*Fails* %s\n", cell(lowerFirst(strings.TrimSpace(fails))))
		}
		if example != "" {
			fmt.Fprintf(&b, "\n[source,python]\n----\n%s\n----\n", strings.TrimPrefix(strings.ReplaceAll(example, "\n  ", "\n"), "  "))
		}
	}
	if len(m.GetConfig().GetFields()) > 0 {
		b.WriteString("\n=== Settings of the plugin\n\nUnder `plugins.lxd` in `sidera.yaml`.\n")
		table(t, &b, "Settings", "plugins.lxd", m.GetConfig(), true)
	}
	b.WriteString("\n=== Settings of the fleet source\n\nUnder `sources.lxd` in `sidera.yaml`.\n")
	table(t, &b, "Settings", "sources.lxd", m.GetFleet(), true)
	got := b.String()
	if *update {
		if err := os.WriteFile(filepath.FromSlash(referenceFile), []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if want := read(t, referenceFile); got != want {
		t.Errorf("%s is stale: run go test ./docs -update", referenceFile)
	}
	if !strings.Contains(chapters(t, "manual/28-*.adoc"), "include::generated/operations.adoc[]") {
		t.Errorf("the reference chapter does not include %s", referenceFile)
	}
}

// fleetChapter is the text of the chapter on the fleet source.
func fleetChapter(t *testing.T) string { return chapters(t, "manual/26-*.adoc") }

// Every setting of sources.lxd is named in the chapter on the fleet source.
func TestFleetSettingsNamed(t *testing.T) {
	var names []string
	for _, f := range manifest(t).GetFleet().GetFields() {
		names = append(names, f.GetName())
	}
	named(t, fleetChapter(t), "the fleet source chapter", names)
}

// constants are the string constants of a Go file.
func constants(t *testing.T, file string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), filepath.FromSlash(file), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
			if s, err := strconv.Unquote(l.Value); err == nil {
				out = append(out, s)
			}
		}
		return true
	})
	return out
}

// Every user.sidera.* key that the fleet source reads, and every variable
// it adds (lxd_*), is named in the chapter on the fleet source.
func TestInstanceKeysNamed(t *testing.T) {
	var names []string
	variable := regexp.MustCompile(`^lxd_[a-z]+$`)
	for _, s := range constants(t, "../internal/lxd/fleet.go") {
		if strings.HasPrefix(s, "user.sidera.") || variable.MatchString(s) {
			if s == "user.sidera.var." {
				s = "user.sidera.var.NAME"
			}
			names = append(names, s)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if !slices.Contains(names, "user.sidera.address") || !slices.Contains(names, "lxd_project") {
		t.Fatalf("the keys of fleet.go are not where this test looks: %v", names)
	}
	named(t, fleetChapter(t), "the fleet source chapter", names)
}

// Every kind of error the plugin raises is named in the chapter on errors.
func TestErrorKindsNamed(t *testing.T) {
	files, err := filepath.Glob("../internal/lxd/*.go")
	if err != nil {
		t.Fatal(err)
	}
	kind := regexp.MustCompile(`sdk\.Errorf\("([a-z_]+)"`)
	var kinds []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		for _, m := range kind.FindAllStringSubmatch(read(t, f), -1) {
			kinds = append(kinds, m[1])
		}
	}
	slices.Sort(kinds)
	named(t, chapters(t, "manual/27-*.adoc"), "the errors chapter", slices.Compact(kinds))
}

// Every path of the code that Part III names exists, so that a file or a
// package renamed fails here.
func TestCodePathsExist(t *testing.T) {
	path := regexp.MustCompile("`((?:cmd|internal|pkg)/[A-Za-z0-9_./-]+)`")
	found := 0
	for _, m := range path.FindAllStringSubmatch(chapters(t, "manual/3*.adoc"), -1) {
		found++
		if _, err := os.Stat(filepath.FromSlash("../" + m[1])); err != nil {
			t.Errorf("Part III names %s, which does not exist", m[1])
		}
	}
	if found == 0 {
		t.Error("Part III names no path of the code")
	}
}
