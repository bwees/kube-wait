package hook

import (
	"path"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const (
	kubectl = "kubectl"
	flux    = "flux"
	helm    = "helm"
)

var (
	tools              = []string{kubectl, flux, helm}
	shells             = []string{"ssh", "bash", "sh", "zsh", "eval"}
	kubectlValueFlags  = []string{"-n", "--namespace", "--context", "--kubeconfig", "--cluster", "--user", "-s", "--server", "--as"}
	watchFlags         = []string{"-w", "--watch", "--watch-only", "--watch=true", "--watch-only=true"}
	followFlags        = []string{"-f", "-F", "--follow", "--follow=true"}
	endlessCommands    = []string{"watch", "stern"}
	doubleQuoteEscapes = strings.NewReplacer(`\"`, `"`, `\$`, `$`, "\\`", "`", `\\`, `\`)
)

type scan struct {
	problem     string
	usesCluster bool
	sleeps      bool
	aliases     map[string]string
}

// findProblem returns why a shell script can block after an error, or an empty string.
// It allows a script that it cannot parse.
func findProblem(script string) string {
	result := scan{aliases: map[string]string{}}
	result.script(script)
	return result.problem
}

func (s *scan) script(script string) {
	file, err := syntax.NewParser().Parse(strings.NewReader(script), "")
	if err == nil {
		s.node(file)
	}
}

func (s *scan) node(root syntax.Node) {
	syntax.Walk(root, func(node syntax.Node) bool {
		switch node := node.(type) {
		case *syntax.FuncDecl:
			s.function(node)
			return false
		case *syntax.WhileClause, *syntax.ForClause:
			if node != root {
				s.loop(node)
				return false
			}
		case *syntax.Stmt:
			s.heredocs(node)
		case *syntax.CallExpr:
			s.assignments(node)
			s.call(words(node))
		}
		return true
	})
}

func (s *scan) merge(inner scan) {
	s.usesCluster = s.usesCluster || inner.usesCluster
	s.sleeps = s.sleeps || inner.sleeps
	if s.problem == "" {
		s.problem = inner.problem
	}
}

func (s *scan) loop(node syntax.Node) {
	inner := scan{aliases: s.aliases}
	inner.node(node)
	if inner.problem == "" && inner.usesCluster && inner.sleeps {
		inner.problem = problemLoop
	}
	s.merge(inner)
}

func (s *scan) function(node *syntax.FuncDecl) {
	inner := scan{aliases: s.aliases}
	inner.node(node.Body)
	s.merge(scan{problem: inner.problem})
	if inner.usesCluster {
		s.aliases[node.Name.Value] = kubectl
	}
}

func (s *scan) assignments(node *syntax.CallExpr) {
	for _, assign := range node.Assigns {
		if assign.Value == nil || assign.Name == nil {
			continue
		}
		fields := strings.Fields(text(assign.Value))
		if len(fields) == 0 {
			continue
		}
		if tool := path.Base(fields[len(fields)-1]); slices.Contains(tools, tool) {
			s.aliases["$"+assign.Name.Value] = tool
		}
	}
}

func (s *scan) heredocs(node *syntax.Stmt) {
	call, isCall := node.Cmd.(*syntax.CallExpr)
	if !isCall || !slices.ContainsFunc(words(call), isShell) {
		return
	}
	for _, redirect := range node.Redirs {
		if redirect.Hdoc != nil {
			s.script(text(redirect.Hdoc))
		}
	}
}

func (s *scan) call(args []string) {
	if len(args) == 0 {
		return
	}
	command := path.Base(args[0])
	if command == "sleep" {
		s.sleeps = true
	}
	if slices.Contains(endlessCommands, command) || command == "tail" && hasFlag(args, followFlags) {
		s.merge(scan{problem: problemEndless})
	}
	if slices.ContainsFunc(args, isShell) {
		for _, arg := range args {
			if strings.ContainsAny(arg, " \n") {
				s.script(arg)
			}
		}
	}
	index := slices.IndexFunc(args, func(arg string) bool { return s.tool(arg) != "" })
	if index < 0 {
		return
	}
	s.usesCluster = true
	if s.problem != "" {
		return
	}
	s.problem = toolProblem(s.tool(args[index]), args[index+1:])
}

func (s *scan) tool(word string) string {
	if tool, found := s.aliases[word]; found {
		return tool
	}
	if base := path.Base(word); slices.Contains(tools, base) {
		return base
	}
	return ""
}

func toolProblem(tool string, args []string) string {
	if end := slices.Index(args, "--"); end >= 0 {
		args = args[:end]
	}
	commands := positional(args)
	if len(commands) == 0 {
		return ""
	}
	switch tool + " " + commands[0] {
	case "flux reconcile":
		if !hasPrefix(args, "--timeout") {
			return problemReconcile
		}
	case "helm install", "helm upgrade", "helm rollback", "helm uninstall":
		if hasPrefix(args, "--wait") {
			return problemHelm
		}
	case "kubectl wait":
		return problemWait
	case "kubectl drain":
		return problemDrain
	case "kubectl rollout":
		if slices.Contains(commands, "status") {
			return problemWait
		}
	case "kubectl get":
		if hasFlag(args, watchFlags) {
			return problemWait
		}
	case "kubectl logs":
		if hasFlag(args, followFlags) {
			return problemEndless
		}
	}
	return ""
}

func hasFlag(args, flags []string) bool {
	return slices.ContainsFunc(args, func(arg string) bool { return slices.Contains(flags, arg) })
}

func hasPrefix(args []string, prefix string) bool {
	return slices.ContainsFunc(args, func(arg string) bool { return strings.HasPrefix(arg, prefix) })
}

func positional(args []string) []string {
	var result []string
	for i := 0; i < len(args); i++ {
		switch {
		case slices.Contains(kubectlValueFlags, args[i]):
			i++
		case !strings.HasPrefix(args[i], "-") && !strings.HasPrefix(args[i], "$"):
			result = append(result, args[i])
		}
	}
	return result
}

func isShell(word string) bool { return slices.Contains(shells, path.Base(word)) }

func words(call *syntax.CallExpr) []string {
	result := make([]string, len(call.Args))
	for i, word := range call.Args {
		result[i] = text(word)
	}
	return result
}

func text(word *syntax.Word) string {
	var result strings.Builder
	writeParts(&result, word.Parts, false)
	return result.String()
}

func writeParts(result *strings.Builder, parts []syntax.WordPart, quoted bool) {
	for _, part := range parts {
		switch part := part.(type) {
		case *syntax.Lit:
			if quoted {
				result.WriteString(doubleQuoteEscapes.Replace(part.Value))
			} else {
				result.WriteString(part.Value)
			}
		case *syntax.SglQuoted:
			result.WriteString(part.Value)
		case *syntax.DblQuoted:
			writeParts(result, part.Parts, true)
		case *syntax.ParamExp:
			if part.Param != nil {
				result.WriteString("$" + part.Param.Value)
			}
		}
	}
}
