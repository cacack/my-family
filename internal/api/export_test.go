package api

// SetVisitorsProtectedForTest has s behave as if it were built with
// repository.AnonymousViewingProtected set to protected, so tests cover both
// sides of the kill switch and pass whichever way it is set.
func (s *Server) SetVisitorsProtectedForTest(protected bool) {
	s.visitorsProtected = protected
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
