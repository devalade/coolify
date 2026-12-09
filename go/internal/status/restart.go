package status

// RestartEvaluation is what one restart-count observation changed.
type RestartEvaluation struct {
	RestartCount        int
	RestartCountChanged bool
	RestartLimitReached bool
	NewGeneration       bool
}

// EvaluateRestartCount compares the observed restart count of a container with
// the stored one.
//
// A lower count is a new generation only when the caller confirmed a new
// deployment; without that confirmation it is a stale read and the stored count
// stays. The restart limit only counts when it is positive.
func EvaluateRestartCount(previousRestartCount, observedRestartCount, maxRestartCount int, newGenerationConfirmed bool) RestartEvaluation {
	newGeneration := newGenerationConfirmed && observedRestartCount < previousRestartCount
	restartCountIncreased := observedRestartCount > previousRestartCount
	restartCountChanged := newGeneration || restartCountIncreased

	evaluation := RestartEvaluation{
		RestartCount:        previousRestartCount,
		RestartCountChanged: restartCountChanged,
		RestartLimitReached: maxRestartCount > 0 && observedRestartCount >= maxRestartCount,
		NewGeneration:       newGeneration,
	}
	if restartCountChanged {
		evaluation.RestartCount = observedRestartCount
	}

	return evaluation
}
