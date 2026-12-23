package main

import (
	"bytes"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func script(t *testing.T, shell string) string {
	t.Helper()
	var out, errs bytes.Buffer
	if c := run(t.Context(), []string{"completion", shell}, &out, &errs); c != 0 {
		t.Fatal(errs.String())
	}
	return out.String()
}

func TestCompletionMatchesUsage(t *testing.T) {
	for _, tunnels := range []bool{true, false} {
		words, flags := completionWords(tunnels)
		text := usage(tunnels)
		if strings.Contains(text, "%!") || strings.Contains(strings.ToLower(text), "tunnel") != tunnels || slices.Contains(words[""], "tunnel") != tunnels || slices.Contains(flags, "--expires") != tunnels {
			t.Error("tunnels in the help or completion with tunnels =", tunnels)
		}
		for _, line := range strings.Split(text, "\n") {
			f := strings.Fields(line)
			if len(f) > 1 && f[0] == "htfi" && !slices.Contains(words[""], f[1]) {
				t.Error("completion lacks", f[1])
			}
			for _, w := range f {
				w = strings.Trim(w, "[],")
				if strings.HasPrefix(w, "--") && !slices.Contains(flags, w) {
					t.Error("completion lacks", w)
				}
			}
		}
		for _, w := range flags {
			if !strings.Contains(text, w) && w != "--no-browser" {
				t.Error("completion offers", w, "but the help doesn't mention it")
			}
		}
	}
	if c := run(t.Context(), []string{"completion", "tcsh"}, &bytes.Buffer{}, &bytes.Buffer{}); c != 2 {
		t.Error("unknown shell exits", c)
	}
}

func TestBashCompletion(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	for line, want := range map[string]string{"htfi dep": "deploy deploys", "htfi dns a": "add", "htfi deploy --pr": "--prod --priority"} {
		w := strings.Fields(line)
		cmd := script(t, "bash") + "\nCOMP_WORDS=(" + line + "); COMP_CWORD=" + string(rune('0'+len(w)-1)) + "; _htfi; echo ${COMPREPLY[@]}"
		out, err := exec.Command(bash, "-c", cmd).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Errorf("%q completes to %q, want %q %v", line, out, want, err)
		}
	}
	for shell, check := range map[string][]string{"zsh": {"zsh", "-n"}, "fish": {"fish", "-n"}} {
		if _, err := exec.LookPath(check[0]); err != nil {
			continue
		}
		c := exec.Command(check[0], check[1:]...)
		c.Stdin = strings.NewReader(script(t, shell))
		if out, err := c.CombinedOutput(); err != nil {
			t.Error(shell, string(out))
		}
	}
	_ = script(t, "powershell")
}
