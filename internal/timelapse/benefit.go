package timelapse

import "time"

// Policy supplies the offer preview's benefit limits and evidence requirements.
type Policy struct {
	ProtectedBuild  string
	MinZones        int
	MinZonesPerRuby float64
	MinSavedTime    time.Duration
	// Observed active return speed, not the calculator's ideal 8050 zones/hour.
	ActiveZonesPerHour float64
	MaxEvidenceAge     time.Duration
}

type Readiness struct {
	Ready     bool
	Reason    string
	SavedTime time.Duration
}

// A preview without a measured pace can still compare zones and prices.
func assessBenefit(policy Policy, zones, rubies int, requirePace bool) Readiness {
	fail := func(reason string) Readiness { return Readiness{Reason: reason} }
	minimum := policy.MinZones
	if minimum <= 0 {
		minimum = 20000
	}
	if zones <= minimum {
		return fail("insufficient zones saved")
	}
	if !validFloat(policy.ActiveZonesPerHour) || policy.ActiveZonesPerHour < 0 || rubies <= 0 || !validFloat(policy.MinZonesPerRuby) || policy.MinZonesPerRuby < 0 || policy.MinSavedTime < 0 {
		return fail("measured active return speed and valid economics required")
	}
	if float64(zones)/float64(rubies) < policy.MinZonesPerRuby {
		return fail("poor zones per ruby")
	}
	if policy.ActiveZonesPerHour == 0 {
		if requirePace || policy.MinSavedTime > 0 {
			return fail("measured active return speed and valid economics required")
		}
		return Readiness{Ready: true}
	}
	seconds := float64(zones) / policy.ActiveZonesPerHour * 3600
	if seconds > float64((24*365*time.Hour)/time.Second) {
		return fail("unsupported active-time estimate")
	}
	saved := time.Duration(seconds * float64(time.Second))
	if saved < policy.MinSavedTime {
		return fail("insufficient active time saved")
	}
	return Readiness{Ready: true, SavedTime: saved}
}
