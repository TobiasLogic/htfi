package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// words drives shell completion. A test checks it against the usage text.
var words = map[string][]string{
	"":           {"login", "logout", "whoami", "status", "version", "update", "init", "deploy", "deploys", "rollback", "logs", "sites", "domains", "dns", "tunnel", "completion", "help"},
	"sites":      {"list", "create", "delete"},
	"domains":    {"list", "create", "delete"},
	"dns":        {"list", "add", "rm"},
	"tunnel":     {"list", "stop"},
	"completion": {"bash", "zsh", "fish", "powershell"},
}

var flags = []string{"--json", "--yes", "--api", "--site", "--prod", "--spa", "--name", "--ttl", "--priority", "--password", "--expires", "--host-header", "--no-inspect", "--inspect-port", "--inspect-memory", "--inspect-unredacted", "--no-browser"}

var tunnelFlagNames = []string{"--password", "--expires", "--host-header", "--no-inspect", "--inspect-port", "--inspect-memory", "--inspect-unredacted"}

// completionWords leaves out the tunnel command and its flags in a build without tunnels.
func completionWords(tunnels bool) (map[string][]string, []string) {
	if tunnels {
		return words, flags
	}
	w := maps.Clone(words)
	delete(w, "tunnel")
	w[""] = slices.DeleteFunc(slices.Clone(words[""]), func(s string) bool { return s == "tunnel" })
	return w, slices.DeleteFunc(slices.Clone(flags), func(s string) bool { return slices.Contains(tunnelFlagNames, s) })
}

func (a *app) completion() error {
	words, flags := completionWords(hasTunnels)
	shell := ""
	if len(a.args) == 1 {
		shell = a.args[0]
	}
	var groups []string
	for k := range words {
		if k != "" {
			groups = append(groups, k)
		}
	}
	slices.Sort(groups)
	list := func(k string) string { return strings.Join(words[k], " ") }
	var b strings.Builder
	switch shell {
	case "bash", "zsh":
		if shell == "zsh" {
			b.WriteString("autoload -Uz bashcompinit && bashcompinit\n")
		}
		b.WriteString("_htfi() {\n  local cur=${COMP_WORDS[COMP_CWORD]} list=\"\"\n  COMPREPLY=()\n  if [[ $cur == -* ]]; then\n")
		fmt.Fprintf(&b, "    list=\"%s\"\n  elif [[ $COMP_CWORD -eq 1 ]]; then\n    list=\"%s\"\n  elif [[ $COMP_CWORD -eq 2 ]]; then\n    case ${COMP_WORDS[1]} in\n", strings.Join(flags, " "), list(""))
		for _, g := range groups {
			fmt.Fprintf(&b, "      %s) list=\"%s\" ;;\n", g, list(g))
		}
		b.WriteString("    esac\n  fi\n  COMPREPLY=($(compgen -W \"$list\" -- \"$cur\"))\n}\ncomplete -o default -F _htfi htfi\n")
	case "fish":
		fmt.Fprintf(&b, "complete -c htfi -n __fish_use_subcommand -f -a '%s'\n", list(""))
		for _, g := range groups {
			fmt.Fprintf(&b, "complete -c htfi -n '__fish_seen_subcommand_from %s; and not __fish_seen_subcommand_from %s' -f -a '%s'\n", g, list(g), list(g))
		}
		for _, f := range flags {
			fmt.Fprintf(&b, "complete -c htfi -l %s\n", strings.TrimPrefix(f, "--"))
		}
	case "powershell":
		b.WriteString("Register-ArgumentCompleter -Native -CommandName htfi -ScriptBlock {\n  param($word, $ast, $cursor)\n  $n = $ast.CommandElements.Count\n  if ($word) { $n-- }\n  $list = @()\n  if ($word -like '-*') {\n")
		fmt.Fprintf(&b, "    $list = '%s'\n  } elseif ($n -eq 1) {\n    $list = '%s'\n  } elseif ($n -eq 2) {\n    switch ($ast.CommandElements[1].Value) {\n", strings.Join(flags, "','"), strings.Join(words[""], "','"))
		for _, g := range groups {
			fmt.Fprintf(&b, "      '%s' { $list = '%s' }\n", g, strings.Join(words[g], "','"))
		}
		b.WriteString("    }\n  }\n  $list | Where-Object { $_ -like \"$word*\" } | ForEach-Object { [System.Management.Automation.CompletionResult]::new($_) }\n}\n")
	default:
		return &usageError{msg: "usage: htfi completion bash|zsh|fish|powershell"}
	}
	_, err := fmt.Fprint(a.stdout, b.String())
	return err
}
