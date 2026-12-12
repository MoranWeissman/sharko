package docsteps

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Bound is a command with this run's values in it, ready to run. It still
// remembers where in the docs it came from.
type Bound struct {
	ID, Pick, Page string
	Line           int // page line of the command
	Words          []string
	PipeBase64     bool
}

// Source is the sentence the suite writes before every docs command, and
// into every failure message for it.
func (b Bound) Source() string {
	return fmt.Sprintf("from docs/site/%s:%d (verify: %s)", b.Page, b.Line, b.ID)
}

// Text is the command as one line, for messages.
func (b Bound) Text() string { return strings.Join(b.Words, " ") }

// Args is every word after the program name.
func (b Bound) Args() []string { return b.Words[1:] }

// Sub says: in the docs example, the text From is an example value. The run
// puts its own value (looked up by Key) in its place. From must be in the
// command, or the bind fails: a renamed example must not pass silently.
type Sub struct{ From, Key string }

// FlagSub says: the docs show this flag with an example value. The run puts
// its own value (looked up by Key) after the flag. The flag must be in the
// command. Flags are replaced by name, never by guessing.
type FlagSub struct{ Flag, Key string }

// Add is extra arguments the suite appends. Every Add must be on the
// allow-list below, and each argument may hold {key} for a run value.
type Add struct{ Args []string }

// AllowedAdds is the short list of things the suite may add to a docs
// command, each with the reason. An Add is allowed when its arguments, joined
// by a space, start with one of these keys. Nothing else may be added, and the
// suite may never drop a flag the docs show.
var AllowedAdds = map[string]string{
	"--set image.repository=": "the chart from the docs would pull a published image; the run uses the image built from this commit",
	"--set image.tag=":        "same: the tag of the image built from this commit",
	"--set image.pullPolicy=": "same: the cluster must not pull a published image by mistake",
	"--server ":               "the CLI has no saved server before login; the suite points it at its own port-forward",
	"--argocd-url ":           "the docs table lists this flag; the example shows only the Git flags and the run needs ArgoCD set up too",
	"--argocd-token ":         "same: the ArgoCD account token",
	"--argocd-namespace ":     "same: the namespace ArgoCD runs in",
	"--auto-merge":            "the docs table lists this flag; kind has nobody to merge the bootstrap pull request",
	"--set argocdNamespace=":  "configuration.md (Which namespace ArgoCD is in) names this one setting for a Sharko whose ArgoCD is not in the namespace argocd; only the gitops-ns run adds it",
	"--values-json ":          "kind's kubelet has no certificate metrics-server trusts, so it needs --kubelet-insecure-tls (the playground does the same)",
}

// exampleValues are words that only appear in docs examples. After binding, a
// command that still holds one of them fails: the suite forgot to bind it.
var exampleValues = []string{
	"my-cluster", "prod-eu", "staging-us", "your-domain", "mypassword", "ghp_xxxx", "123456789012", "your-org",
}

var placeholderRe = regexp.MustCompile(`<[A-Za-z0-9_.-]+>`)

// foreign are flags that could aim a command at another cluster. A docs
// block may not hold them. The suite adds its own --kubeconfig, and the
// default context (which can be a work cluster) must never be reachable.
var foreignFlags = []string{"--kubeconfig", "--kube-context", "--cluster", "--user", "--kube-apiserver", "--kube-token"}

const contextPlaceholder = "<argocd-context>"

// contextPlaceholders are the two words a docs block may put after --context.
// The first is for the ArgoCD cluster, the second for the cluster a check
// looks at (check-your-install.md). Both are dropped when a command is bound.
var contextPlaceholders = map[string]bool{contextPlaceholder: true, "<cluster-context>": true}

var allowedPrograms = map[string]bool{"helm": true, "kubectl": true, "sharko": true}

var keyRe = regexp.MustCompile(`\{([a-z0-9-]+)\}`)

func expand(s string, vals map[string]string) (string, error) {
	var missing []string
	out := keyRe.ReplaceAllStringFunc(s, func(m string) string {
		k := m[1 : len(m)-1]
		v, ok := vals[k]
		if !ok {
			missing = append(missing, k)
		}
		return v
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("the suite gave no value for %q", missing[0])
	}
	return out, nil
}

// checkCommand applies the rules that hold for every command in a marked
// block, run or not: only helm, kubectl and sharko, and nothing that aims at
// another cluster.
func checkCommand(c Command) error {
	if len(c.Words) == 0 {
		return fmt.Errorf("empty command")
	}
	prog := c.Words[0]
	if !allowedPrograms[prog] {
		return fmt.Errorf("`%s` is not a command the suite may run. Only helm, kubectl and sharko are allowed", prog)
	}
	for i, w := range c.Words {
		name := w
		if k := strings.Index(w, "="); k > 0 && strings.HasPrefix(w, "--") {
			name = w[:k]
		}
		for _, f := range foreignFlags {
			if prog != "sharko" && name == f {
				return fmt.Errorf("`%s` is in a docs block. A docs block must never aim the suite at another cluster; the suite adds its own --kubeconfig", f)
			}
		}
		if prog != "sharko" && (name == "--server" || name == "-s") {
			return fmt.Errorf("`%s` is in a docs block. A docs block must never aim the suite at another cluster", name)
		}
		if prog != "sharko" && name == "--context" {
			if w != "--context" || i+1 >= len(c.Words) || !contextPlaceholders[c.Words[i+1]] {
				return fmt.Errorf("`--context` may only be followed by the placeholder %s or <cluster-context>. A docs block must never aim the suite at another cluster", contextPlaceholder)
			}
		}
	}
	return nil
}

// bind puts a run's values into one command. It fails, in plain words, when
// the docs and the pick no longer fit each other.
func bind(c Command, blk Block, id string, p Pick, vals map[string]string) (Bound, error) {
	if err := checkCommand(c); err != nil {
		return Bound{}, err
	}
	// Drop the known placeholder --context pair.
	var words []string
	for i := 0; i < len(c.Words); i++ {
		if c.Words[i] == "--context" && i+1 < len(c.Words) && contextPlaceholders[c.Words[i+1]] {
			i++
			continue
		}
		words = append(words, c.Words[i])
	}
	for _, f := range p.Flags {
		v, err := expand("{"+f.Key+"}", vals)
		if err != nil {
			return Bound{}, err
		}
		found := false
		for i := range words {
			if words[i] == f.Flag && i+1 < len(words) {
				words[i+1] = v
				found = true
				break
			}
			if strings.HasPrefix(words[i], f.Flag+"=") {
				words[i] = f.Flag + "=" + v
				found = true
				break
			}
		}
		if !found {
			return Bound{}, fmt.Errorf("the docs command no longer shows the flag %s, and the suite fills in its value", f.Flag)
		}
	}
	for _, s := range p.Subs {
		v, err := expand("{"+s.Key+"}", vals)
		if err != nil {
			return Bound{}, err
		}
		found := false
		for i := range words {
			if strings.Contains(words[i], s.From) {
				words[i] = strings.ReplaceAll(words[i], s.From, v)
				found = true
			}
		}
		if !found {
			return Bound{}, fmt.Errorf("the docs command no longer shows the example value %q, and the suite replaces it with its own", s.From)
		}
	}
	if p.PortForward {
		done := false
		for i := range words {
			m := portPairRe.FindStringSubmatch(words[i])
			if m == nil {
				continue
			}
			port, err := expand("{port}", vals)
			if err != nil {
				return Bound{}, err
			}
			n, _ := strconv.Atoi(port)
			switch n {
			case 8080, 13000, 18443:
				return Bound{}, fmt.Errorf("the local port %d is one the suite never uses", n)
			}
			words[i] = port + ":" + m[2]
			done = true
		}
		if !done {
			return Bound{}, fmt.Errorf("the docs command has no local-port:remote-port word any more")
		}
	}
	for _, a := range p.Adds {
		var ex []string
		for _, x := range a.Args {
			v, err := expand(x, vals)
			if err != nil {
				return Bound{}, err
			}
			ex = append(ex, v)
		}
		joined := strings.Join(a.Args, " ")
		ok := false
		for k := range AllowedAdds {
			if strings.HasPrefix(joined, k) {
				ok = true
			}
		}
		if !ok {
			return Bound{}, fmt.Errorf("the suite wants to add %q to a docs command, which is not on the allow-list of added flags", joined)
		}
		words = append(words, ex...)
	}
	for _, w := range words {
		if m := placeholderRe.FindString(w); m != "" {
			return Bound{}, fmt.Errorf("the placeholder %s is still in the command after the run's values went in", m)
		}
		for _, ex := range exampleValues {
			if strings.Contains(w, ex) {
				return Bound{}, fmt.Errorf("the example value %q is still in the command after the run's values went in. The suite must replace it", ex)
			}
		}
	}
	return Bound{ID: id, Pick: p.Name, Page: blk.Page, Line: blk.BodyLine + c.Line - 1, Words: words, PipeBase64: c.PipeBase64}, nil
}

var portPairRe = regexp.MustCompile(`^(\d+):(\d+)$`)

// PortForward reads what a bound `kubectl port-forward` command names: the
// namespace, the target (for example svc/sharko), and both ports. The suite
// opens the forward itself, to the service and port the docs name.
func PortForward(b Bound) (ns, target string, local, remote int, err error) {
	w := b.Words
	if len(w) < 3 || w[0] != "kubectl" || w[1] != "port-forward" {
		return "", "", 0, 0, fmt.Errorf("%s: not a kubectl port-forward command", b.Source())
	}
	for i := 2; i < len(w); i++ {
		switch {
		case w[i] == "-n" || w[i] == "--namespace":
			if i+1 < len(w) {
				ns = w[i+1]
				i++
			}
		case strings.HasPrefix(w[i], "--namespace="):
			ns = strings.TrimPrefix(w[i], "--namespace=")
		case portPairRe.MatchString(w[i]):
			m := portPairRe.FindStringSubmatch(w[i])
			local, _ = strconv.Atoi(m[1])
			remote, _ = strconv.Atoi(m[2])
		case !strings.HasPrefix(w[i], "-") && target == "":
			target = w[i]
		}
	}
	if ns == "" || target == "" || remote == 0 {
		return "", "", 0, 0, fmt.Errorf("%s: the port-forward command must name a namespace, a target and a port pair", b.Source())
	}
	return ns, target, local, remote, nil
}
