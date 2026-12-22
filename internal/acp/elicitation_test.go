package acp

import "testing"

func TestElicitationOutcomes(t *testing.T) {
	accepted := AcceptElicitation(map[string]any{"q1": "2"})
	if accepted.Action != ElicitationAccept || accepted.Content["q1"] != "2" {
		t.Errorf("accepted = %+v", accepted)
	}
	cancelled := CancelledElicitation()
	if cancelled.Action != ElicitationCancel || cancelled.Content != nil {
		t.Errorf("cancelled = %+v", cancelled)
	}
	declined := DeclinedElicitation()
	if declined.Action != ElicitationDecline || declined.Content != nil {
		t.Errorf("declined = %+v", declined)
	}
}
