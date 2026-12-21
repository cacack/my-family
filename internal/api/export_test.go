package api

// UnprotectVisitorsForTest has s refuse visitors, as if
// repository.AnonymousViewingProtected were false, so the kill switch can be
// tested while it is off.
func (s *Server) UnprotectVisitorsForTest() {
	s.visitorsProtected = false
}

// TreeWritesHeldForTest reports whether a write holds the write gate, which
// keeps the tree from being emptied (#1869).
func (s *Server) TreeWritesHeldForTest() bool {
	if !s.writes.mu.TryLock() {
		return true
	}
	s.writes.mu.Unlock()
	return false
}

// StopImportsForTest stops a running GEDCOM import, as Shutdown does first,
// without waiting for it.
func (s *Server) StopImportsForTest() {
	s.imports.stop()
}
