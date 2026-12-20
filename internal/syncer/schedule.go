package syncer

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tuxdrive/tuxdrive/internal/store"
)

const MaxScheduleRules = 20

// ScheduleDecision summarizes the active schedule effect at a given timestamp.
type ScheduleDecision struct {
	Paused             bool
	BandwidthLimitKbps int
}

// ValidateScheduleRules checks that all schedule rules conform to the API contract.
func ValidateScheduleRules(rules []store.ScheduleRule) error {
	if len(rules) > MaxScheduleRules {
		return fmt.Errorf("máximo de %d regras de agendamento permitido", MaxScheduleRules)
	}
	for i, r := range rules {
		if strings.TrimSpace(r.ID) == "" {
			return fmt.Errorf("regra %d: id é obrigatório", i+1)
		}
		for _, d := range r.Days {
			if d < 0 || d > 6 {
				return fmt.Errorf("regra %q: dia %d fora do intervalo 0..6", r.ID, d)
			}
		}
		if _, err := parseHHMM(r.StartTime); err != nil {
			return fmt.Errorf("regra %q: startTime inválido (%w)", r.ID, err)
		}
		if _, err := parseHHMM(r.EndTime); err != nil {
			return fmt.Errorf("regra %q: endTime inválido (%w)", r.ID, err)
		}
		switch r.Action {
		case "pause", "limit_bandwidth":
		default:
			return fmt.Errorf("regra %q: action deve ser 'pause' ou 'limit_bandwidth'", r.ID)
		}
		if r.BandwidthLimitKbps < 0 {
			return fmt.Errorf("regra %q: bandwidthLimitKbps não pode ser negativo", r.ID)
		}
	}
	return nil
}

// EvaluateSchedule computes whether automatic sync is paused and/or bandwidth-limited at now.
func EvaluateSchedule(now time.Time, enabled bool, rules []store.ScheduleRule) ScheduleDecision {
	if !enabled || len(rules) == 0 {
		return ScheduleDecision{}
	}
	weekday := int(now.Weekday())
	prevWeekday := (weekday + 6) % 7
	curMin := now.Hour()*60 + now.Minute()

	var out ScheduleDecision
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		startMin, err1 := parseHHMM(r.StartTime)
		endMin, err2 := parseHHMM(r.EndTime)
		if err1 != nil || err2 != nil {
			continue
		}

		matched := false
		if startMin == endMin {
			matched = dayMatches(weekday, r.Days)
		} else if startMin < endMin {
			matched = curMin >= startMin && curMin < endMin && dayMatches(weekday, r.Days)
		} else {
			// Overnight window (e.g. 22:00 -> 06:00)
			if curMin >= startMin && dayMatches(weekday, r.Days) {
				matched = true
			} else if curMin < endMin && dayMatches(prevWeekday, r.Days) {
				matched = true
			}
		}

		if !matched {
			continue
		}
		switch r.Action {
		case "pause":
			out.Paused = true
		case "limit_bandwidth":
			if r.BandwidthLimitKbps > 0 {
				out.BandwidthLimitKbps = MinPositiveKbps(out.BandwidthLimitKbps, r.BandwidthLimitKbps)
			}
		}
	}
	return out
}

func dayMatches(weekday int, days []int) bool {
	if len(days) == 0 {
		return true
	}
	for _, d := range days {
		if d == weekday {
			return true
		}
	}
	return false
}

func parseHHMM(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if len(s) != 5 || s[2] != ':' {
		return 0, fmt.Errorf("formato esperado HH:MM")
	}
	hh, err1 := strconv.Atoi(s[:2])
	mm, err2 := strconv.Atoi(s[3:])
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, fmt.Errorf("horário fora de 00:00..23:59")
	}
	return hh*60 + mm, nil
}
