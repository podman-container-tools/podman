package unfocus

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/onsi/ginkgo/v2/ginkgo/command"
)

func BuildUnfocusCommand() command.Command {
	return command.Command{
		Name:     "unfocus",
		Usage:    "ginkgo unfocus",
		ShortDoc: "Recursively unfocus any focused tests under the current directory",
		DocLink:  "filtering-specs",
		Command: func(_ []string, _ []string) {
			unfocusSpecs()
		},
	}
}

func unfocusSpecs() {
	fmt.Println("Scanning for focus...")

	goFiles := make(chan string)
	go func() {
		unfocusDir(goFiles, ".")
		close(goFiles)
	}()

	const workers = 10
	wg := sync.WaitGroup{}
	wg.Add(workers)

	for range workers {
		go func() {
			for path := range goFiles {
				unfocusFile(path)
			}
			wg.Done()
		}()
	}

	wg.Wait()
}

func unfocusDir(goFiles chan string, path string) {
	files, err := os.ReadDir(path)
	if err != nil {
		fmt.Println(err.Error())
		return
	}

	for _, f := range files {
		switch {
		case f.IsDir() && shouldProcessDir(f.Name()):
			unfocusDir(goFiles, filepath.Join(path, f.Name()))
		case !f.IsDir() && shouldProcessFile(f.Name()):
			goFiles <- filepath.Join(path, f.Name())
		}
	}
}

func shouldProcessDir(basename string) bool {
	return basename != "vendor" && !strings.HasPrefix(basename, ".")
}

func shouldProcessFile(basename string) bool {
	return strings.HasSuffix(basename, ".go")
}

func unfocusFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Printf("error reading file '%s': %s\n", path, err.Error())
		return
	}

	ast, err := parser.ParseFile(token.NewFileSet(), path, bytes.NewReader(data), parser.ParseComments)
	if err != nil {
		fmt.Printf("error parsing file '%s': %s\n", path, err.Error())
		return
	}

	eliminations := scanForFocus(ast, data)
	if len(eliminations) == 0 {
		return
	}

	fmt.Printf("...updating %s\n", path)
	backup, err := writeBackup(path, data)
	if err != nil {
		fmt.Printf("error creating backup file: %s\n", err.Error())
		return
	}

	if err := updateFile(path, data, eliminations); err != nil {
		fmt.Printf("error writing file '%s': %s\n", path, err.Error())
		return
	}

	os.Remove(backup)
}

func writeBackup(path string, data []byte) (string, error) {
	t, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path))

	if err != nil {
		return "", fmt.Errorf("error creating temporary file: %w", err)
	}
	defer t.Close()

	if _, err := io.Copy(t, bytes.NewReader(data)); err != nil {
		return "", fmt.Errorf("error writing to temporary file: %w", err)
	}

	return t.Name(), nil
}

func updateFile(path string, data []byte, eliminations [][]int64) error {
	if err := validateEliminations(data, eliminations); err != nil {
		return err
	}

	to, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("error opening file for writing '%s': %w\n", path, err)
	}
	defer to.Close()

	from := bytes.NewReader(data)
	var cursor int64
	for _, eliminationRange := range eliminations {
		positionToEliminate, lengthToEliminate := eliminationRange[0]-1, eliminationRange[1]
		if _, err := io.CopyN(to, from, positionToEliminate-cursor); err != nil {
			return fmt.Errorf("error copying data: %w", err)
		}

		cursor = positionToEliminate + lengthToEliminate

		if _, err := from.Seek(lengthToEliminate, io.SeekCurrent); err != nil {
			return fmt.Errorf("error seeking to position in buffer: %w", err)
		}
	}

	if _, err := io.Copy(to, from); err != nil {
		return fmt.Errorf("error copying end data: %w", err)
	}

	return nil
}

// validateEliminations runs before the file is truncated, so a bad range can never cost the user their file.
func validateEliminations(data []byte, eliminations [][]int64) error {
	var cursor int64
	for _, eliminationRange := range eliminations {
		position, length := eliminationRange[0]-1, eliminationRange[1]
		if position < cursor || length < 0 || position+length > int64(len(data)) {
			return fmt.Errorf("invalid range to eliminate: %d bytes at offset %d", length, position)
		}
		cursor = position + length
	}
	return nil
}

func scanForFocus(file *ast.File, data []byte) (eliminations [][]int64) {
	packages := ginkgoPackageNames(file)
	// Dot imports are file-scoped: a bare Focus is the decorator only in a file that dot-imports Ginkgo,
	// anywhere else it is the user's own identifier.
	dotImported := dotImportsFocus(file)
	dotFocused := dotImportedFocusedNames(file)

	ast.Inspect(file, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}

		if i := focusedCallIdent(c.Fun, packages, dotFocused); i != nil {
			eliminations = append(eliminations, []int64{int64(i.Pos()), 1})
		}

		var focusArgs []int
		for idx, arg := range c.Args {
			if isFocusDecorator(arg, packages, dotImported) {
				focusArgs = append(focusArgs, idx)
			}
		}
		eliminations = append(eliminations, focusDecoratorEliminations(c, focusArgs, data)...)

		return true
	})

	// a decorator can come after a container body that has eliminations of its own
	sort.Slice(eliminations, func(i, j int) bool {
		return eliminations[i][0] < eliminations[j][0]
	})

	return eliminations
}

// ginkgoPackageNames returns the names the file uses for the Ginkgo packages it imports by name.
func ginkgoPackageNames(file *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, spec := range file.Imports {
		path := strings.Trim(spec.Path.Value, "\"`")
		name := ""
		switch {
		case path == "github.com/onsi/ginkgo/v2" || path == "github.com/onsi/ginkgo":
			name = "ginkgo"
		case strings.HasPrefix(path, "github.com/onsi/ginkgo/v2/dsl/"):
			name = filepath.Base(path)
		default:
			continue
		}
		if spec.Name != nil {
			name = spec.Name.Name
		}
		names[name] = true
	}
	return names
}

// focusedCallIdent returns the identifier of a call to an F-function: `pkg.FIt` for one of the Ginkgo packages,
// or a bare `FIt` that a dot import of a Ginkgo package provides.
func focusedCallIdent(fun ast.Expr, packages map[string]bool, dotFocused map[string]bool) *ast.Ident {
	switch e := fun.(type) {
	case *ast.Ident:
		if dotFocused[e.Name] {
			return e
		}
	case *ast.SelectorExpr:
		if x, ok := e.X.(*ast.Ident); ok && packages[x.Name] && isFocus(e.Sel.Name) {
			return e.Sel
		}
	}
	return nil
}

// The F-functions each package exports: Ginkgo V1 has FIt and friends, but no Focus decorator or FDescribeTableSubtree.
var focusedNamesByPackage = map[string][]string{
	"github.com/onsi/ginkgo":                  {"FDescribe", "FContext", "FWhen", "FIt", "FSpecify"},
	"github.com/onsi/ginkgo/extensions/table": {"FDescribeTable", "FEntry"},
	"github.com/onsi/ginkgo/v2":               {"FDescribe", "FContext", "FWhen", "FIt", "FSpecify", "FDescribeTable", "FDescribeTableSubtree", "FEntry"},
	"github.com/onsi/ginkgo/v2/dsl/core":      {"FDescribe", "FContext", "FWhen", "FIt", "FSpecify"},
	"github.com/onsi/ginkgo/v2/dsl/table":     {"FDescribeTable", "FDescribeTableSubtree", "FEntry"},
}

func dotImportedFocusedNames(file *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, spec := range file.Imports {
		if spec.Name == nil || spec.Name.Name != "." {
			continue
		}
		for _, name := range focusedNamesByPackage[strings.Trim(spec.Path.Value, "\"`")] {
			names[name] = true
		}
	}
	return names
}

func dotImportsFocus(file *ast.File) bool {
	for _, spec := range file.Imports {
		if spec.Name == nil || spec.Name.Name != "." {
			continue
		}
		switch strings.Trim(spec.Path.Value, "\"`") {
		case "github.com/onsi/ginkgo/v2", "github.com/onsi/ginkgo/v2/dsl/decorators":
			return true
		}
	}
	return false
}

func isFocusDecorator(arg ast.Expr, packages map[string]bool, dotImported bool) bool {
	switch e := arg.(type) {
	case *ast.Ident:
		return dotImported && e.Name == "Focus"
	case *ast.SelectorExpr:
		x, ok := e.X.(*ast.Ident)
		return ok && packages[x.Name] && e.Sel.Name == "Focus"
	}
	return false
}

// Each run of adjacent Focus arguments is removed as one range: the ranges must not overlap
// because updateFile copies the data between them in order.
func focusDecoratorEliminations(c *ast.CallExpr, focusArgs []int, data []byte) (eliminations [][]int64) {
	for i := 0; i < len(focusArgs); {
		first, last := focusArgs[i], focusArgs[i]
		for i++; i < len(focusArgs) && focusArgs[i] == last+1; i++ {
			last = focusArgs[i]
		}

		start, end := int64(c.Args[first].Pos()), int64(c.Args[last].End())

		if last == len(c.Args)-1 && first > 0 {
			// the last arguments: remove the comma before them
			start = int64(c.Args[first-1].End())
			eliminations = append(eliminations, []int64{start, end - start})
			continue
		}

		// remove the comma after them, if there is one, and the spaces up to the next argument
		offset := end - 1
		for offset < int64(len(data)) && isSpace(data[offset], true) {
			offset++
		}
		if offset < int64(len(data)) && data[offset] == ',' {
			offset++
			for offset < int64(len(data)) && isSpace(data[offset], false) {
				offset++
			}
			if newline := lineBreakLength(data, offset); newline > 0 && startsOwnLine(data, start-1) {
				// the arguments fill their lines: take the lines whole
				for start > 1 && isSpace(data[start-2], false) {
					start--
				}
				offset += newline
			}
			end = offset + 1
		}

		eliminations = append(eliminations, []int64{start, end - start})
	}
	return eliminations
}

func lineBreakLength(data []byte, offset int64) int64 {
	switch {
	case offset < int64(len(data)) && data[offset] == '\n':
		return 1
	case offset+1 < int64(len(data)) && data[offset] == '\r' && data[offset+1] == '\n':
		return 2
	}
	return 0
}

func startsOwnLine(data []byte, offset int64) bool {
	for offset > 0 && isSpace(data[offset-1], false) {
		offset--
	}
	return offset == 0 || data[offset-1] == '\n'
}

func isSpace(b byte, orNewline bool) bool {
	return b == ' ' || b == '\t' || (orNewline && (b == '\r' || b == '\n'))
}

func isFocus(name string) bool {
	switch name {
	case "FDescribe", "FContext", "FIt", "FDescribeTable", "FDescribeTableSubtree", "FEntry", "FSpecify", "FWhen":
		return true
	default:
		return false
	}
}
