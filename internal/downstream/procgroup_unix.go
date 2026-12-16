//go:build unix

package downstream

// adopt на Unix ничего не делает: группа процессов уже задана childAttr
// (Setpgid), Job нужен только Windows.
func (c *groupConn) adopt() error { return nil }
