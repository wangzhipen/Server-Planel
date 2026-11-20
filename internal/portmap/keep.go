package portmap

// The recycle bin keeps a deleted mapping (B8-06, 2026-11 inspection): the
// rule as it was, put back with its port and listening again when enabled.

// Kept returns a mapping's rule as stored.
func (s *Service) Kept(id string) (Rule, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item := s.rules[id]
	if item == nil {
		return Rule{}, false
	}
	return item.rule, true
}

// PutBack restores a deleted mapping. No other mapping may hold its port (as
// in Create, whatever the protocol) and none may have its ID.
func (s *Service) PutBack(rule Rule) error {
	if rule.ID == "" || rule.HostID == "" || rule.ListenPort <= 0 {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rules == nil {
		s.rules = map[string]*runtime{}
	}
	if s.rules[rule.ID] != nil {
		return ErrInvalid
	}
	for _, item := range s.rules {
		if item.rule.ListenPort == rule.ListenPort {
			return ErrPortInUse
		}
	}
	item := &runtime{rule: rule, allow: parseAllow(rule.AllowFrom)}
	s.rules[rule.ID] = item
	if rule.Enabled {
		s.listen(item)
	}
	if err := s.saveLocked(); err != nil {
		s.stop(item)
		delete(s.rules, rule.ID)
		return err
	}
	return nil
}

// Withdraw removes a mapping a restore put back (the restore's undo).
func (s *Service) Withdraw(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	item := s.rules[id]
	if item == nil {
		return nil
	}
	s.stop(item)
	delete(s.rules, id)
	return s.saveLocked()
}
