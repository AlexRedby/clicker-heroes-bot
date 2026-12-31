package ancientcalc

import "strconv"

// SteamBuild is the client on which the Quick Ascension export sequence was observed.
const SteamBuild = "1.0e12-5684"

// A paid credit can advance the reset counters without closing the active
// run. Never treat missing Steam run evidence as an ordinary reset.
func (save ancientSave) needsQuickCheck() bool {
	current := save.Stats.CurrentAscension
	if current == nil {
		return save.Build == SteamBuild
	}
	id, idErr := prestigeInteger(current.ID, "current Ascension")
	count, countErr := prestigeInteger(save.AscensionsThisTranscension, "Ascensions this Transcension")
	if idErr != nil || countErr != nil {
		return save.Build == SteamBuild
	}
	return id != count
}

// Steam increases both counters on Quick Ascension. The live record keeps
// its original ID and start time until an ordinary Ascension closes it.
func (save ancientSave) matchesRun(id, count int) bool {
	if id == count {
		return true
	}
	return id < count && save.hasLiveSteamRecord(id)
}

func (save ancientSave) hasLiveSteamRecord(id int) bool {
	current, cycle := save.Stats.CurrentAscension, save.Stats.CurrentTranscension
	if save.Build != SteamBuild || current == nil || cycle == nil || len(cycle.Ascensions) > 10000 {
		return false
	}
	start, err := gildInteger(current.StartTime, "run start")
	if err != nil || start == 0 || current.StartTime != current.EndTime || cycle.Ascensions[strconv.Itoa(id)] != *current {
		return false
	}
	for key, row := range cycle.Ascensions {
		n, err := strconv.Atoi(key)
		if err != nil || n < 0 || n > id || strconv.Itoa(n) != key || string(row.ID) != key || row.Transcension != cycle.ID {
			return false
		}
	}
	return true
}

// Skipped IDs are not completed runs. Only accept gaps when every recorded
// interval joins the next one exactly, from run zero through the live run.
func (save ancientSave) continuousSteamHistory(ids []int, current int) bool {
	if len(ids) == 0 || ids[0] != 0 || !save.hasLiveSteamRecord(current) {
		return false
	}
	rows := save.Stats.CurrentTranscension.Ascensions
	for i, id := range ids {
		next := current
		if i+1 < len(ids) {
			next = ids[i+1]
		}
		r := rows[strconv.Itoa(id)]
		start, err := gildInteger(r.StartTime, "run start")
		end, endErr := gildInteger(r.EndTime, "run end")
		if err != nil || endErr != nil || start == 0 || end <= start || r.EndTime != rows[strconv.Itoa(next)].StartTime {
			return false
		}
	}
	return true
}
