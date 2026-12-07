package frontend

// hideSet is an immutable set of macro names (the hide set of a token). It
// is a persistent binary search tree ordered by (hash, name), so adding a
// name shares all but one root-to-leaf path with the original and copying a
// token's set is free. A nil hideSet is the empty set. Hash order keeps the
// tree balanced in expectation whatever the order names are added in, which
// matters for chains of macros that each expand to the next.
type hideSet = *hideNode

type hideNode struct {
	hash        uint64
	name        string
	left, right *hideNode
	size        int
}

func hideHash(name string) uint64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(name); i++ {
		h = (h ^ uint64(name[i])) * 1099511628211
	}
	return h
}

func (n *hideNode) count() int {
	if n == nil {
		return 0
	}
	return n.size
}

func hideCompare(h1 uint64, n1 string, h2 uint64, n2 string) int {
	switch {
	case h1 < h2:
		return -1
	case h1 > h2:
		return 1
	case n1 < n2:
		return -1
	case n1 > n2:
		return 1
	}
	return 0
}

func (n *hideNode) has(name string) bool {
	if n == nil {
		return false
	}
	return n.hasHashed(hideHash(name), name)
}

func (n *hideNode) hasHashed(h uint64, name string) bool {
	for n != nil {
		switch c := hideCompare(h, name, n.hash, n.name); {
		case c < 0:
			n = n.left
		case c > 0:
			n = n.right
		default:
			return true
		}
	}
	return false
}

// add returns the set with name included; the receiver is unchanged.
func (n *hideNode) add(name string) hideSet {
	return n.addHashed(hideHash(name), name)
}

func (n *hideNode) addHashed(h uint64, name string) hideSet {
	if n == nil {
		return &hideNode{hash: h, name: name, size: 1}
	}
	c := hideCompare(h, name, n.hash, n.name)
	if c == 0 {
		return n
	}
	copied := *n
	if c < 0 {
		copied.left = n.left.addHashed(h, name)
		if copied.left == n.left {
			return n
		}
	} else {
		copied.right = n.right.addHashed(h, name)
		if copied.right == n.right {
			return n
		}
	}
	copied.size = 1 + copied.left.count() + copied.right.count()
	return &copied
}

func (n *hideNode) each(visit func(*hideNode)) {
	if n == nil {
		return
	}
	n.left.each(visit)
	visit(n)
	n.right.each(visit)
}

// union adds the members of the smaller set to the larger one.
func (n *hideNode) union(other hideSet) hideSet {
	if n == other || other == nil {
		return n
	}
	if n == nil {
		return other
	}
	big, small := n, other
	if small.size > big.size {
		big, small = small, big
	}
	result := big
	small.each(func(m *hideNode) { result = result.addHashed(m.hash, m.name) })
	return result
}

// intersect returns the members of n that are also in other.
func (n *hideNode) intersect(other hideSet) hideSet {
	if n == other || n == nil {
		return n
	}
	if other == nil {
		return nil
	}
	var result hideSet
	small, big := n, other
	if small.size > big.size {
		small, big = big, small
	}
	small.each(func(m *hideNode) {
		if big.hasHashed(m.hash, m.name) {
			result = result.addHashed(m.hash, m.name)
		}
	})
	return result
}
