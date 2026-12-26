package vcs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type replayStep struct {
	Action string
	ID     string
}

var todoActions = map[string]string{
	"pick": "pick", "p": "pick", "edit": "edit", "e": "edit", "reword": "reword", "r": "reword",
	"squash": "squash", "s": "squash", "fixup": "fixup", "f": "fixup", "drop": "drop", "d": "drop", "break": "break", "b": "break",
}

func replayLabel(s string) bool {
	return s != "" && !strings.ContainsAny(s, " \r\n\t\x00#") && validRef("refs/rewritten/"+s) == nil
}
func mergeStep(action string) bool {
	words := strings.Fields(action)
	if len(words) < 3 || words[0] != "merge" || words[1] != "-C" && words[1] != "-c" {
		return false
	}
	for _, s := range words[2:] {
		if !replayLabel(s) {
			return false
		}
	}
	return true
}
func foldStep(action string) bool {
	return action == "squash" || action == "fixup" || action == "fixup -C" || action == "fixup -c"
}

// Restrict edits to commits still in this rebase. This also rejects
// duplicate picks, unknown commands and ambiguous abbreviated IDs.
func parseTodo(data string, allowed []replayStep, hasPrevious bool) ([]replayStep, error) {
	ids := map[string]bool{}
	for _, item := range allowed {
		if validOID(item.ID) && item.Action != "exec" && item.Action != "label" && item.Action != "reset" {
			ids[item.ID] = true
		}
	}
	used := map[string]bool{}
	var steps []replayStep
	for i, line := range strings.Split(strings.TrimPrefix(data, "\ufeff"), "\n") {
		words := strings.Fields(line)
		if len(words) == 0 || strings.HasPrefix(words[0], "#") {
			continue
		}
		if words[0] == "exec" || words[0] == "x" {
			line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), words[0]))
			if line == "" || strings.ContainsAny(line, "\x00\r") {
				return nil, errors.New("invalid exec step")
			}
			steps = append(steps, replayStep{"exec", line})
			continue
		}
		if words[0] == "label" || words[0] == "l" || words[0] == "reset" || words[0] == "t" {
			if len(words) != 2 || !replayLabel(words[1]) {
				return nil, fmt.Errorf("invalid label on line %d", i+1)
			}
			action := "reset"
			if words[0] == "l" || words[0] == "label" {
				action = "label"
			}
			steps = append(steps, replayStep{action, words[1]})
			continue
		}
		action := todoActions[words[0]]
		if words[0] == "merge" || words[0] == "m" {
			if len(words) < 4 || words[1] != "-C" && words[1] != "-c" {
				return nil, errors.New("merge expects -C or -c, original commit and labels")
			}
			action = "merge " + words[1]
			for _, word := range words[3:] {
				if strings.HasPrefix(word, "#") {
					break
				}
				if !replayLabel(word) {
					return nil, errors.New("invalid merge label")
				}
				action += " " + word
			}
			if !mergeStep(action) {
				return nil, errors.New("merge needs a label")
			}
			words = words[1:]
		}
		if action == "break" && len(words) == 1 {
			steps = append(steps, replayStep{Action: action})
			continue
		}
		if action == "fixup" && len(words) > 1 && (words[1] == "-C" || words[1] == "-c") {
			action += " " + words[1]
			words = words[1:]
		}
		if action == "" || action == "break" || len(words) < 2 || len(words[1]) < 4 || foldStep(action) && !hasPrevious {
			return nil, fmt.Errorf("invalid rebase instruction on line %d", i+1)
		}
		token := strings.ToLower(words[1])
		id := ""
		if ids[token] {
			id = token
		} else {
			for candidate := range ids {
				if strings.HasPrefix(candidate, token) {
					if id != "" {
						return nil, fmt.Errorf("ambiguous rebase commit on line %d", i+1)
					}
					id = candidate
				}
			}
		}
		if id == "" || used[id] {
			return nil, fmt.Errorf("unknown or repeated rebase commit on line %d", i+1)
		}
		used[id] = true
		if action != "drop" {
			hasPrevious = true
		}
		steps = append(steps, replayStep{action, id})
	}
	if len(used) == 0 && !hasPrevious && len(allowed) > 0 {
		return nil, errors.New("empty rebase plan, use explicit drop instructions to omit all commits")
	}
	return steps, nil
}

func (r *repo) autosquash(steps []replayStep) ([]replayStep, error) {
	var groups [][]replayStep
	subjects := map[string]int{}
	for _, step := range steps {
		c, err := r.getCommit(step.ID)
		if err != nil {
			return nil, err
		}
		subject, _, _ := strings.Cut(c.message, "\n")
		kind, target, ok := strings.Cut(subject, "! ")
		if ok && (kind == "fixup" || kind == "squash" || kind == "amend") && target != "" {
			index, matched := subjects[target]
			if !matched {
				for i, g := range groups {
					if len(target) >= 4 && strings.HasPrefix(g[0].ID, target) {
						index, matched = i, true
						break
					}
				}
			}
			if matched {
				if kind == "amend" {
					kind = "fixup -C"
				}
				step.Action = kind
				groups[index] = append(groups[index], step)
				continue
			}
		}
		subjects[subject] = len(groups)
		groups = append(groups, []replayStep{step})
	}
	var result []replayStep
	for _, g := range groups {
		result = append(result, g...)
	}
	return result, nil
}

func editorSetting(sequence bool) string {
	global := func(section string) string {
		for _, file := range configPaths() {
			if v := configValue(file, section, "editor"); v != "" {
				return v
			}
		}
		return ""
	}
	if sequence {
		if v := os.Getenv("GIT_SEQUENCE_EDITOR"); v != "" {
			return v
		}
		if v := global("sequence"); v != "" {
			return v
		}
	}
	if v := os.Getenv("GIT_EDITOR"); v != "" {
		return v
	}
	if v := global("core"); v != "" {
		return v
	}
	for _, key := range []string{"VISUAL", "EDITOR"} {
		if v := os.Getenv(key); v != "" {
			return v
		}
	}
	return ""
}

const editLimit = 8 << 20

func readEdit(src io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(src, editLimit+1))
	if err != nil {
		return "", err
	}
	if len(b) > editLimit || strings.ContainsRune(string(b), 0) {
		return "", errors.New("invalid or oversized rebase input")
	}
	return string(b), nil
}

// Use a private scratch directory instead of executing anything from the
// repository. Pass a literal filename and wait for the editor to exit.
func (r *repo) editText(sequence bool, initial string, optional bool) (string, error) {
	program := editorSetting(sequence)
	if program == ":" {
		return initial, nil
	}
	if program == "" {
		st, err := os.Stdin.Stat()
		if err != nil || st.Mode()&os.ModeCharDevice == 0 {
			if optional {
				return initial, nil
			}
			return "", errors.New("no editor configured, set GIT_SEQUENCE_EDITOR or GIT_EDITOR, or supply --todo")
		}
		program = "vi"
		if runtime.GOOS == "windows" {
			program = "notepad.exe"
		}
	}
	args, err := literalArgs(program)
	if filepath.IsAbs(program) && exists(program) {
		args, err = []string{program}, nil
	}
	if err != nil {
		return "", errors.New("editor must be an executable with literal arguments")
	}
	dir, err := os.MkdirTemp("", "revfloe-edit-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	name := "COMMIT_EDITMSG"
	if sequence {
		name = "git-rebase-todo"
	}
	file := filepath.Join(dir, name)
	if err = os.WriteFile(file, []byte(initial), 0600); err != nil {
		return "", err
	}
	cmd := exec.Command(args[0], append(args[1:], file)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Dir = r.root
	cmd.Env = childEnv()
	if err = cmd.Run(); err != nil {
		return "", fmt.Errorf("rebase editor failed: %w", err)
	}
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("editor did not leave a regular file")
	}
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return readEdit(f)
}

func (r *repo) editTodo(items []replayStep, prior bool, opt options) ([]replayStep, error) {
	var data string
	var err error
	if opt.has("--todo") {
		if opt["--todo"] == "-" {
			data, err = readEdit(os.Stdin)
		} else {
			f, e := os.Open(opt["--todo"])
			if e != nil {
				return nil, e
			}
			defer f.Close()
			data, err = readEdit(f)
		}
	} else {
		var b strings.Builder
		for _, item := range items {
			if item.Action == "label" || item.Action == "reset" || item.Action == "exec" {
				fmt.Fprintln(&b, item.Action, item.ID)
				continue
			}
			if item.Action == "break" {
				b.WriteString("break\n")
				continue
			}
			c, err := r.getCommit(item.ID)
			if err != nil {
				return nil, err
			}
			title, _, _ := strings.Cut(c.message, "\n")
			if mergeStep(item.Action) {
				parts := strings.Fields(item.Action)
				fmt.Fprintf(&b, "merge %s %s %s # %s\n", parts[1], item.ID, strings.Join(parts[2:], " "), strings.TrimSpace(title))
			} else {
				fmt.Fprintf(&b, "%s %s %s\n", item.Action, item.ID, strings.TrimSpace(title))
			}
		}
		b.WriteString("\n# Reorder lines to replay changes from top to bottom.\n# p pick, r reword, e edit, s squash, f fixup [-c|-C], d drop, b break, x exec, l label, t reset, m merge -C\n# Removing a line omits its commit. Use drop to explicitly discard it.\n")
		data, err = r.editText(true, b.String(), false)
	}
	if err != nil {
		return nil, err
	}
	return parseTodo(data, items, prior)
}

func (r *repo) editMessage(initial string, optional bool) (string, error) {
	text, err := r.editText(false, strings.TrimRight(initial, "\n")+"\n", optional)
	if err != nil {
		return "", err
	}
	var kept []string
	for _, line := range strings.Split(strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n"), "\n") {
		if !strings.HasPrefix(line, "#") {
			kept = append(kept, line)
		}
	}
	message := strings.TrimSpace(strings.Join(kept, "\n"))
	if message == "" {
		return "", errors.New("empty commit message")
	}
	return message, nil
}
