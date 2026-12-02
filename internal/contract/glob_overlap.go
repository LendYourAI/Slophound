package contract

import (
	"sort"
	"strings"
)

type globTokenKind int

const (
	tokLit globTokenKind = iota
	tokQMark
	tokStar
	tokStarStar
	tokStarStarSlash
)

type globToken struct {
	kind globTokenKind
	lit  byte
}

type globNFA struct {
	start       int
	accept      map[int]bool
	transitions map[int]map[byte][]int
	eps         map[int][]int
}

func compileGlobNFA(pat string, alphabet []byte) globNFA {
	pat = strings.TrimPrefix(pat, "./")
	if strings.HasSuffix(pat, "/") {
		pat += "**"
	}

	var tokens []globToken
	for i := 0; i < len(pat); {
		switch {
		case strings.HasPrefix(pat[i:], "**/"):
			tokens = append(tokens, globToken{kind: tokStarStarSlash})
			i += 3
		case strings.HasPrefix(pat[i:], "**"):
			tokens = append(tokens, globToken{kind: tokStarStar})
			i += 2
		case pat[i] == '*':
			tokens = append(tokens, globToken{kind: tokStar})
			i++
		case pat[i] == '?':
			tokens = append(tokens, globToken{kind: tokQMark})
			i++
		default:
			tokens = append(tokens, globToken{kind: tokLit, lit: pat[i]})
			i++
		}
	}

	transitions := make(map[int]map[byte][]int)
	eps := make(map[int][]int)
	nextID := 0
	newState := func() int {
		s := nextID
		nextID++
		return s
	}
	addEdge := func(u int, sym byte, v int) {
		m := transitions[u]
		if m == nil {
			m = make(map[byte][]int)
			transitions[u] = m
		}
		m[sym] = append(m[sym], v)
	}
	addEps := func(u, v int) {
		eps[u] = append(eps[u], v)
	}

	nonSlash := make([]byte, 0, len(alphabet))
	for _, c := range alphabet {
		if c != '/' {
			nonSlash = append(nonSlash, c)
		}
	}

	start := newState()
	cur := start
	for _, tok := range tokens {
		nxt := newState()
		switch tok.kind {
		case tokLit:
			addEdge(cur, tok.lit, nxt)
		case tokQMark:
			for _, c := range nonSlash {
				addEdge(cur, c, nxt)
			}
		case tokStar:
			for _, c := range nonSlash {
				addEdge(cur, c, cur)
			}
			addEps(cur, nxt)
		case tokStarStar:
			for _, c := range alphabet {
				addEdge(cur, c, cur)
			}
			addEps(cur, nxt)
		case tokStarStarSlash:
			addEps(cur, nxt)
			mid := newState()
			for _, c := range alphabet {
				addEdge(cur, c, mid)
				addEdge(mid, c, mid)
			}
			addEdge(mid, '/', nxt)
		}
		cur = nxt
	}

	return globNFA{
		start:       start,
		accept:      map[int]bool{cur: true},
		transitions: transitions,
		eps:         eps,
	}
}

func (n globNFA) epsClosure(states map[int]bool) map[int]bool {
	seen := make(map[int]bool, len(states))
	stack := make([]int, 0, len(states))
	for s := range states {
		seen[s] = true
		stack = append(stack, s)
	}
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, nxt := range n.eps[s] {
			if !seen[nxt] {
				seen[nxt] = true
				stack = append(stack, nxt)
			}
		}
	}
	return seen
}

func (n globNFA) step(states map[int]bool, sym byte) map[int]bool {
	next := make(map[int]bool)
	for s := range states {
		if m := n.transitions[s]; m != nil {
			for _, nxt := range m[sym] {
				next[nxt] = true
			}
		}
	}
	if len(next) == 0 {
		return nil
	}
	return n.epsClosure(next)
}

func hasAccept(states, accept map[int]bool) bool {
	for s := range states {
		if accept[s] {
			return true
		}
	}
	return false
}

func stateKey(a, b map[int]bool, nonEmpty bool) string {
	sa := make([]int, 0, len(a))
	for s := range a {
		sa = append(sa, s)
	}
	sb := make([]int, 0, len(b))
	for s := range b {
		sb = append(sb, s)
	}
	sort.Ints(sa)
	sort.Ints(sb)
	var buf strings.Builder
	if nonEmpty {
		buf.WriteByte('1')
	} else {
		buf.WriteByte('0')
	}
	for _, x := range sa {
		buf.WriteByte(',')
		buf.WriteString(itoaFast(x))
	}
	buf.WriteByte('|')
	for _, x := range sb {
		buf.WriteByte(',')
		buf.WriteString(itoaFast(x))
	}
	return buf.String()
}

func itoaFast(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}

// GlobsOverlap reports whether there exists at least one non-empty path matched by both patA and patB.
func GlobsOverlap(patA, patB string) bool {
	charSet := make(map[byte]bool)
	for _, p := range []string{patA, patB} {
		for i := 0; i < len(p); i++ {
			c := p[i]
			if c != '*' && c != '?' && c != '/' {
				charSet[c] = true
			}
		}
	}
	alphabet := make([]byte, 0, len(charSet)+2)
	for c := range charSet {
		alphabet = append(alphabet, c)
	}
	sort.Slice(alphabet, func(i, j int) bool { return alphabet[i] < alphabet[j] })
	alphabet = append(alphabet, 0, '/')

	nfaA := compileGlobNFA(patA, alphabet)
	nfaB := compileGlobNFA(patB, alphabet)

	initA := nfaA.epsClosure(map[int]bool{nfaA.start: true})
	initB := nfaB.epsClosure(map[int]bool{nfaB.start: true})

	type item struct {
		a        map[int]bool
		b        map[int]bool
		nonEmpty bool
	}
	queue := []item{{a: initA, b: initB, nonEmpty: false}}
	visited := map[string]bool{stateKey(initA, initB, false): true}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.nonEmpty && hasAccept(cur.a, nfaA.accept) && hasAccept(cur.b, nfaB.accept) {
			return true
		}
		for _, c := range alphabet {
			na := nfaA.step(cur.a, c)
			if len(na) == 0 {
				continue
			}
			nb := nfaB.step(cur.b, c)
			if len(nb) == 0 {
				continue
			}
			key := stateKey(na, nb, true)
			if !visited[key] {
				visited[key] = true
				queue = append(queue, item{a: na, b: nb, nonEmpty: true})
			}
		}
	}
	return false
}
