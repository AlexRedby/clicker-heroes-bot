package bot

// Timelapse preparation holds one owned clicker unassigned for Nogardnit.
// Activation is serialized with dispatch; the caller also drops queued placements
// that no longer satisfy commandAllowed before submitting any native input.
func (p *autoClickerPlanner) beginIdlePreparation(frame gameFrame) {
	if p.reserveIdle {
		return
	}
	p.reserveIdle = true
	p.reserveAfter = max(frame.id, p.lastPoolFrame.id)
}

// Keep this policy through F8, periodic repair and an uncertain purchase outcome.
// End it explicitly after a reconciled outcome or cancellation. Reapply it if
// the caller replaces the entire planner after an Ascension or process restart.
func (p *autoClickerPlanner) endIdlePreparation() {
	p.reserveIdle = false
	p.reserveAfter = 0
}

// This is a policy gate for both planning and queued-input validation. It does
// not reject the command's own pending record created before native dispatch.
func (p *autoClickerPlanner) commandAllowed(a autoClickerCommand) bool {
	return !p.reserveIdle || a.pool.known && a.pool.available > 1 && a.pool.total >= a.pool.available
}

// A request alone cannot establish readiness. Require a newly recognized pool
// after activation, reconcile it with the current frame, and wait for submitted
// or ambiguous placements. An exhausted pool stays not ready; this helper never
// detaches assignments, purchases clickers or spends rubies.
func (p *autoClickerPlanner) idlePreparationReady(frame gameFrame, pool autoClickerPool) bool {
	before := p.lastPoolFrame
	return p.reserveIdle && p.pending == nil && !p.blocked && !p.uncertainFooter && pool.known && pool.available >= 1 && pool.total >= pool.available &&
		pool == p.lastPool && before.id > p.reserveAfter && autoClickerPoolFrameStable(before, frame)
}
