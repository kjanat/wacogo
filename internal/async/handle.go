package async

// ReserveHandle obtains a non-waitable ID in the same index space as
// streams, futures, waitable sets and subtasks. A resource must never alias
// a waitable simply because both happen to be live in the same instance.
func (s *Scheduler) ReserveHandle() uint32 {
	id := s.allocate()
	delete(s.slots, id)
	return id
}

// ReleaseHandle returns an ID allocated by ReserveHandle after the resource
// table has invalidated the entry.
func (s *Scheduler) ReleaseHandle(id uint32) {
	s.free = append(s.free, id)
}
