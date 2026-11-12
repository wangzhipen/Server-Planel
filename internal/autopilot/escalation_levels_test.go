package autopilot

import "testing"

func TestEscalationLevelsAreLaterAndAtMostThree(t *testing.T) {
	settings := Settings{Escalation: EscalationSettings{Enabled: true, Minutes: 15, Channels: []string{"group"}, More: []EscalationLevel{
		{Minutes: 10, Channels: []string{"early"}}, // before the first level
		{Minutes: 30, Channels: []string{"sms"}},
		{Minutes: 45}, // no channel
		{Minutes: 60, Channels: []string{"phone"}},
		{Minutes: 90, Channels: []string{"fourth"}}, // a fourth level
	}}}.normalized()
	more := settings.Escalation.More
	if len(more) != 2 || more[0].Channels[0] != "sms" || more[1].Channels[0] != "phone" {
		t.Fatalf("levels %+v", more)
	}
	if empty := (Settings{}).normalized(); empty.Escalation.More == nil {
		t.Fatal("levels must be an empty list, not null")
	}
}
