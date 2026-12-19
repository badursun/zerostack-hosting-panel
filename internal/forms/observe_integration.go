//go:build integration

package forms

// BodyReadsInFlight reports how many request bodies are being read right now. The
// acceptance test uses it to see that slow bodies occupy and then free their places.
func (s *Service) BodyReadsInFlight() int { return int(s.bodyReads.Load()) }
