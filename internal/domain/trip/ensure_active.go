package trip

func (t *Trip) EnsureActive() error {
	if t.Status != StatusActive {
		return ErrTripCompleted
	}
	return nil
}
