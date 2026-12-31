package bot

// The event loop is the only writer. Workers receive a channel and return
// the read ID with the result. A frame can feed several independent reads.
type pipelineReads struct {
	jobs     [analysisCount]chan analysisJob
	pending  [analysisCount]uint64
	minFrame [analysisCount]uint64
	latest   [analysisCount]observation
	nextID   uint64
}

func (r *pipelineReads) init(timelapse bool) {
	for kind := analysisKind(0); kind < analysisCount; kind++ {
		if !timelapse && (kind == timelapseAnalysis || kind == quickOfferAnalysis) {
			continue
		}
		r.jobs[kind] = make(chan analysisJob, 1)
	}
}

// Fast observations may replace their waiting frame. Slow reads keep a
// reservation until completion or invalidation, including zone-only OCR.
// Export and Timelapse use their own receipts and submit directly.
func (r *pipelineReads) submit(kind analysisKind, job analysisJob) bool {
	if r.jobs[kind] == nil || r.pending[kind] != 0 || job.frame.id < r.minFrame[kind] {
		return false
	}
	if kind != fishAnalysis && kind != skillAnalysis && !(kind == progressionAnalysis && job.modeOnly) {
		r.nextID++
		job.readID = r.nextID
		r.pending[kind] = job.readID
	}
	replaceJob(r.jobs[kind], job)
	return true
}

func (r *pipelineReads) finish(out *observation, generation, layout uint64) bool {
	kind := out.kind
	if r.pending[kind] != out.readID {
		return false
	}
	if out.readID != 0 {
		if out.frame.generation != generation || out.frame.layout != layout {
			return false
		}
		r.pending[kind] = 0
	}
	return out.frame.id >= r.minFrame[kind]
}

// Cache a copy. Follow-up jobs and diagnostics still need the original pixels.
// Only retain images for results that will be compared with a later screen.
func (r *pipelineReads) remember(out *observation) {
	cached := &r.latest[out.kind]
	*cached = *out
	switch out.kind {
	case fishAnalysis, skillAnalysis, progressionAnalysis:
		cached.frame.image = nil
	case heroAnalysis:
		// The hero runner owns the row. Only the upgrade footer is also
		// rechecked from this cache during startup and clicker placement.
		if !out.upgrades && out.startup != startupUpgrades {
			cached.frame.image, cached.hero.frame.image = nil, nil
		}
	case mercenaryAnalysis:
		// The mercenary planner owns the roster and its visual checks.
		cached.frame.image = nil
		cached.mercenary = mercenaryObservation{}
	}
}

// Reject a running read without waiting for it and discard any queued frame.
func (r *pipelineReads) invalidate(kind analysisKind, minFrame uint64) {
	r.minFrame[kind] = max(r.minFrame[kind], minFrame)
	r.latest[kind] = observation{}
	r.pending[kind] = 0
	discardWaitingJob(r.jobs[kind])
}

// Screen changes are checked separately from input barriers. In particular,
// a running pickup read remains usable across ordinary tabs.
func (r *pipelineReads) resetScreen() {
	clear(r.latest[:])
	clear(r.pending[:])
	for kind, ch := range r.jobs {
		switch analysisKind(kind) {
		case exportAnalysis, timelapseAnalysis, quickOfferAnalysis:
			// Only the owner can release a pending transaction.
		default:
			discardWaitingJob(ch)
		}
	}
}

func (p *gamePipeline) invalidateReads(kinds ...analysisKind) {
	for _, kind := range kinds {
		p.reads.invalidate(kind, p.frame.id+1)
	}
}
