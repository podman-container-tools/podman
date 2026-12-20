// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"

	flags "github.com/jessevdk/go-flags"
)

// Shell completion works in two ways:
//
//   - the scripts printed by "swagger completion" call "swagger __complete", following the
//     protocol of github.com/spf13/cobra (the scripts are rendered by hack/completion-scripts);
//   - bash may run swagger itself with "complete -C swagger swagger", which sets COMP_LINE.
//
// Both answer with the completions of the go-flags parser.

const (
	// goFlagsCompletion is the environment variable that switches a go-flags parser to completion.
	goFlagsCompletion = "GO_FLAGS_COMPLETION"

	// completeRequest and completeNoDescRequest are the hidden commands that the completion
	// scripts call, with the words of the command line. The last word is the one to complete.
	completeRequest       = "__complete"
	completeNoDescRequest = "__completeNoDesc"

	shellPowerShell = "powershell"
)

//go:embed completion/swagger.bash completion/swagger.zsh completion/swagger.fish completion/swagger.ps1
var completionScripts embed.FS

// shellScripts maps each supported shell to its completion script.
var shellScripts = map[string]string{ //nolint:gochecknoglobals // static table
	"bash":          "completion/swagger.bash",
	"zsh":           "completion/swagger.zsh",
	"fish":          "completion/swagger.fish",
	shellPowerShell: "completion/swagger.ps1",
}

func supportedShells() []string {
	shells := make([]string, 0, len(shellScripts))
	for shell := range shellScripts {
		shells = append(shells, shell)
	}
	slices.Sort(shells)

	return shells
}

// completions returns the go-flags completions of args.
func completions(parser *flags.Parser, args []string) ([]flags.Completion, error) {
	if err := os.Setenv(goFlagsCompletion, "1"); err != nil {
		return nil, err
	}

	var items []flags.Completion
	parser.CompletionHandler = func(completed []flags.Completion) {
		items = completed
	}

	if _, err := parser.ParseArgs(args); err != nil {
		return nil, err
	}

	if len(args) > 0 {
		dashOptions(items, args[len(args)-1])
	}

	return items, nil
}

// dashOptions writes the options in items with dashes when word, the word to complete, starts with a dash.
//
// On Windows, go-flags completes "--wa" to "/watch".
func dashOptions(items []flags.Completion, word string) {
	if !strings.HasPrefix(word, "-") {
		return
	}

	for i, item := range items {
		name, isSlash := strings.CutPrefix(item.Item, "/")
		switch {
		case !isSlash:
			continue
		case len(name) == 1:
			items[i].Item = "-" + name
		default:
			items[i].Item = "--" + name
		}
	}
}

// completeScriptRequest answers a request of a completion script: one completion per line, with
// a description after a tab unless noDesc is set, then the directive ":0".
//
// Directive 0 lets the shell complete file names when there is no completion. When all the
// completions are file names, it returns none: the shell completes files better (directories,
// quoting).
func completeScriptRequest(parser *flags.Parser, args []string, noDesc bool, w io.Writer) error {
	items, err := completions(parser, args)
	if err != nil {
		return err
	}

	if !allFiles(items) {
		for _, item := range items {
			line := item.Item
			if desc, _, _ := strings.Cut(item.Description, "\n"); desc != "" && !noDesc {
				line += "\t" + desc
			}
			if _, werr := fmt.Fprintln(w, line); werr != nil {
				return werr
			}
		}
	}

	_, err = fmt.Fprintln(w, ":0")

	return err
}

func allFiles(items []flags.Completion) bool {
	if len(items) == 0 {
		return false
	}

	for _, item := range items {
		if _, err := os.Stat(item.Item); err != nil {
			return false
		}
	}

	return true
}

// bashCompletionArgs returns the words to complete when bash runs swagger for completion, as set
// up with "complete -C" (see docs/doc-site/usage/cli_helpers.md).
//
// Bash then sets COMP_LINE (the command line) and COMP_POINT (the cursor position in it). The
// words are those of COMP_LINE up to the cursor, without the program name. The last word is the
// one to complete: it is empty when the cursor follows a space.
//
// It returns false when COMP_LINE is not set, and when GO_FLAGS_COMPLETION is set (go-flags
// completion requested directly).
func bashCompletionArgs(getenv func(string) string) ([]string, bool) {
	line := getenv("COMP_LINE")
	if line == "" || getenv(goFlagsCompletion) != "" {
		return nil, false
	}

	if point, err := strconv.Atoi(getenv("COMP_POINT")); err == nil && point >= 0 && point < len(line) {
		line = line[:point]
	}

	words := strings.Fields(line)
	if len(words) == 0 {
		return nil, false
	}

	args := words[1:]
	if r := []rune(line); unicode.IsSpace(r[len(r)-1]) {
		args = append(args, "")
	}

	return args, true
}

// completeBashCommand prints to w the completions of args, one per line, as bash expects from
// "complete -C".
//
// When all the completions are file names, it prints none: with "-o default", bash then
// completes file names itself.
func completeBashCommand(parser *flags.Parser, args []string, w io.Writer) error {
	items, err := completions(parser, args)
	if err != nil || allFiles(items) {
		return err
	}

	for _, item := range items {
		if _, err := fmt.Fprintln(w, item.Item); err != nil {
			return err
		}
	}

	return nil
}

// shellName is the shell argument of "swagger completion". It completes to the supported shells.
type shellName string

func (shellName) Complete(match string) []flags.Completion {
	var items []flags.Completion
	for _, shell := range supportedShells() {
		if strings.HasPrefix(shell, match) {
			items = append(items, flags.Completion{Item: shell})
		}
	}

	return items
}

// completionCommand prints the completion script of a shell.
type completionCommand struct {
	NoDescriptions bool `description:"complete without descriptions" long:"no-descriptions"`

	Args struct {
		Shell shellName `description:"bash, zsh, fish or powershell (default: the shell named by $SHELL)" positional-arg-name:"shell"`
	} `positional-args:"yes"`

	out    io.Writer
	getenv func(string) string
}

//nolint:dupword // the help text holds the command "complete -o default -C swagger swagger"
const completionLongDescription = `Print the shell completion script for swagger.

With no shell, the command uses the name of the shell in $SHELL (powershell on Windows when $SHELL is not set). $SHELL is your login shell: name the shell in your startup files.

Bash: add this line to ~/.bashrc:
source <(swagger completion bash)

Or write the script where the bash-completion package loads it:
swagger completion bash > ~/.local/share/bash-completion/completions/swagger

Or let bash run swagger to complete, without a script and without descriptions:
complete -o default -C swagger swagger

Zsh: add this line to ~/.zshrc, after compinit:
source <(swagger completion zsh)

Or write the script as _swagger in a directory of $fpath:
swagger completion zsh > "${fpath[1]}/_swagger"

Fish:
swagger completion fish > ~/.config/fish/completions/swagger.fish

PowerShell: add this line to your profile:
swagger completion powershell | Out-String | Invoke-Expression

Start a new shell for the setup to take effect.`

// Execute prints the script.
func (c *completionCommand) Execute(_ []string) error {
	shell := string(c.Args.Shell)
	if shell == "" {
		detected, err := detectShell(c.getenvOrDefault())
		if err != nil {
			return err
		}
		shell = detected
	}

	script, err := completionScript(shell, c.NoDescriptions)
	if err != nil {
		return err
	}

	out := c.out
	if out == nil {
		out = os.Stdout
	}
	_, err = io.WriteString(out, script)

	return err
}

func (c *completionCommand) getenvOrDefault() func(string) string {
	if c.getenv != nil {
		return c.getenv
	}

	return os.Getenv
}

// completionScript returns the completion script of shell.
//
// Without descriptions, the script calls "__completeNoDesc" instead of "__complete".
func completionScript(shell string, noDesc bool) (string, error) {
	pth, ok := shellScripts[shell]
	if !ok {
		return "", fmt.Errorf("unsupported shell %q: use one of %s", shell, strings.Join(supportedShells(), ", "))
	}

	b, err := completionScripts.ReadFile(pth)
	if err != nil {
		return "", err
	}

	script := string(b)
	if noDesc {
		script = strings.Replace(script, " "+completeRequest+" ", " "+completeNoDescRequest+" ", 1)
	}

	return script, nil
}

// detectShell returns the supported shell that $SHELL names.
func detectShell(getenv func(string) string) (string, error) {
	shellPath := getenv("SHELL")
	if shellPath == "" {
		if runtime.GOOS == "windows" {
			return shellPowerShell, nil
		}

		return "", errors.New("$SHELL is not set: name the shell, one of " + strings.Join(supportedShells(), ", "))
	}

	shell := strings.TrimSuffix(filepath.Base(shellPath), ".exe")
	if shell == "pwsh" {
		shell = shellPowerShell
	}
	if _, ok := shellScripts[shell]; !ok {
		return "", fmt.Errorf("unsupported shell %q in $SHELL: name the shell, one of %s", shell, strings.Join(supportedShells(), ", "))
	}

	return shell, nil
}
