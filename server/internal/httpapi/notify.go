package httpapi

func (s *Server) notify(spaceID, entityType, entityID, action string, version int) {
	if s.hub == nil {
		return
	}
	s.hub.Notify(spaceID, entityType, entityID, action, version, 0)
}
