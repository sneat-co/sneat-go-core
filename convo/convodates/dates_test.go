package convodates

import (
	"testing"
	"time"
)

func TestExtractDateTime(t *testing.T) {
	now := time.Date(2026, 7, 20, 10, 0, 0, 0, time.UTC) // Monday, July 20, 2026

	tests := []struct {
		name     string
		text     string
		wantRest string
		wantDate string
		wantTime string
	}{
		{
			name:     "empty text",
			text:     "",
			wantRest: "",
			wantDate: "",
			wantTime: "",
		},
		{
			name:     "today and 3pm",
			text:     "meeting today at 3pm",
			wantRest: "meeting  ",
			wantDate: "2026-07-20",
			wantTime: "15:00",
		},
		{
			name:     "tomorrow and 9:30am",
			text:     "flight tomorrow at 9:30am",
			wantRest: "flight  ",
			wantDate: "2026-07-21",
			wantTime: "09:30",
		},
		{
			name:     "12am midnight",
			text:     "starts at 12am",
			wantRest: "starts ",
			wantDate: "",
			wantTime: "00:00",
		},
		{
			name:     "12pm noon",
			text:     "lunch at 12pm",
			wantRest: "lunch ",
			wantDate: "",
			wantTime: "12:00",
		},
		{
			name:     "invalid time ignored",
			text:     "party at 25:99pm",
			wantRest: "party at 25:99pm",
			wantDate: "",
			wantTime: "",
		},
		{
			name:     "iso date valid",
			text:     "event on 2026-08-15 at 14:00",
			wantRest: "event  ",
			wantDate: "2026-08-15",
			wantTime: "14:00",
		},
		{
			name:     "iso date invalid",
			text:     "event on 2026-99-99",
			wantRest: "event on 2026-99-99",
			wantDate: "",
			wantTime: "",
		},
		{
			name:     "same weekday advances 7 days",
			text:     "call on monday",
			wantRest: "call ",
			wantDate: "2026-07-27",
			wantTime: "",
		},
		{
			name:     "different weekday",
			text:     "meeting on wednesday",
			wantRest: "meeting ",
			wantDate: "2026-07-22",
			wantTime: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rest, date, timeOfDay := ExtractDateTime(tt.text, now)
			if rest != tt.wantRest {
				t.Errorf("ExtractDateTime(%q) rest = %q, want %q", tt.text, rest, tt.wantRest)
			}
			if date != tt.wantDate {
				t.Errorf("ExtractDateTime(%q) date = %q, want %q", tt.text, date, tt.wantDate)
			}
			if timeOfDay != tt.wantTime {
				t.Errorf("ExtractDateTime(%q) timeOfDay = %q, want %q", tt.text, timeOfDay, tt.wantTime)
			}
		})
	}
}
