package imagescan

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/notifications"
)

// Constants of ScanNotifications.
const (
	E21cMaxNotifiedCandidates = 200
	E21cDigestPendingHours    = 24
	E21cAlertHoldMinutes      = 60
	E21cBaselineRescanHours   = 2
)

// E21cSignalEntry is one relevant finding with an exploit signal.
type E21cSignalEntry struct {
	Finding    Finding
	Action     *SecurityAction
	Held       bool
	Incomplete bool
	ScanID     int64
	ScannedAt  *time.Time
}

// E21cCurrentState is ScanNotifications::current.
type E21cCurrentState struct {
	Scans             []models.ImageScan
	Signal            []E21cSignalEntry
	Fixable           []Finding
	Candidates        map[string]map[string]bool
	Present           map[string]bool
	CandidatesChecked bool
	Pending           bool
}

// E21cCheckState is ScanNotifications::checkState.
type E21cCheckState struct {
	Outstanding bool
	Incomplete  bool
}

// E21cDigestPlan is ScanNotifications::digestPlan.
type E21cDigestPlan struct {
	Baseline            bool
	NewFixable          []Finding
	NewSignalFixable    []Finding
	NewCandidates       []string
	NewSignalCandidates []string
	Pending             bool
	CheckReported       bool
	HeldDigests         int
	Mark                E21cDigestMark
}

// E21cDigestMark is the row update a digest applies.
type E21cDigestMark struct {
	Baseline        bool
	OwnerType       string
	OwnerID         int64
	TeamID          int64
	ReadIDs         []string
	ReadDigestIDs   []string
	ReadCandidates  []string
	AddIDs          []string
	AddDigestIDs    []string
	AddCandidates   []string
	Present         []string
	Offered         []string
	PruneIDs        bool
	PruneCandidates bool
	CheckReported   *bool
	HeldDigests     *int
}

// E21cAfterScan is ScanNotifications::afterScan.
func E21cAfterScan(ctx context.Context, scan *models.ImageScan, deploymentID *int64, candidateCheck, checkGaveUp bool, dispatchAlert func(ctx context.Context, scanID int64, scannedAt *time.Time) error) error {
	if scan == nil || scan.ID == 0 || scan.Status != models.ImageScanCompleted {
		return nil
	}
	owner, err := E21cLoadOwner(ctx, scan.ResourceType, scan.ResourceID)
	if err != nil {
		return err
	}
	teamID, err := E21cTeamIDOfOwner(ctx, owner)
	if err != nil {
		return err
	}
	explicit := deploymentID != nil
	if deploymentID == nil && scan.DeploymentQueueID != nil {
		value := *scan.DeploymentQueueID
		deploymentID = &value
	}
	if teamID == 0 {
		return nil
	}
	if deploymentID != nil {
		preview, err := E21cIsPreviewDeployment(ctx, *deploymentID)
		if err != nil {
			return err
		}
		if preview {
			return nil
		}
	}
	var released *int64
	if checkGaveUp {
		value := scan.ID
		released = &value
	}

	type outcome struct {
		alert []E21cSignalEntry
		held  map[int64]*time.Time
	}
	result, err := db.TransactionValue(ctx, func(ctx context.Context) (outcome, error) {
		state, err := e21cStateRow(ctx, owner)
		if err != nil {
			return outcome{}, err
		}
		current, err := e21cCurrentState(ctx, owner, nil, released)
		if err != nil {
			return outcome{}, err
		}
		if len(current.Scans) == 0 {
			return outcome{}, nil
		}
		if state == nil {
			return outcome{}, e21cCreateState(ctx, owner, teamID, current, deploymentID)
		}
		if state.IsBaseline && (candidateCheck || e21cExtendsBaseline(ctx, state, deploymentID, explicit)) {
			recorded := current
			if candidateCheck {
				recorded, err = e21cCurrentState(ctx, owner, []models.ImageScan{*scan}, released)
				if err != nil {
					return outcome{}, err
				}
			}
			ids := []string{}
			for _, entry := range recorded.Signal {
				ids = append(ids, entry.Finding.ID)
			}
			digestIDs := []string{}
			for _, finding := range recorded.Fixable {
				digestIDs = append(digestIDs, finding.ID)
			}
			state.NotifiedIDs = e21cJSONListPointer(e21cMerge(e21cJSONList(state.NotifiedIDs), ids))
			state.DigestIDs = e21cJSONListPointer(e21cMerge(e21cJSONList(state.DigestIDs), digestIDs))
			state.NotifiedCandidates = e21cJSONListPointer(e21cCapCandidates(append(e21cJSONList(state.NotifiedCandidates), e21cCandidateKeys(recorded.Candidates)...)))
			if err := model.Save(ctx, state); err != nil {
				return outcome{}, fmt.Errorf("save the notification state of %s %d: %w", owner.MorphType, e21cOwnerID(owner), err)
			}

			return outcome{}, nil
		}

		notified := e21cIDSet(e21cJSONList(state.NotifiedIDs))
		alert := []E21cSignalEntry{}
		held := map[int64]*time.Time{}
		for _, entry := range current.Signal {
			if e21cFindingInIDs(entry.Finding, notified) {
				continue
			}
			if entry.Held {
				held[entry.ScanID] = entry.ScannedAt

				continue
			}
			alert = append(alert, entry)
			for _, id := range append([]string{entry.Finding.ID}, entry.Finding.Aliases...) {
				notified[strings.ToLower(id)] = true
			}
		}
		withAction := []Finding{}
		for _, entry := range alert {
			if entry.Action != nil {
				withAction = append(withAction, entry.Finding)
			}
		}
		state.IsBaseline = false
		state.NotifiedIDs = e21cJSONListPointer(e21cMerge(e21cJSONList(state.NotifiedIDs), e21cFindingIDs(alertFindings(alert))))
		state.DigestIDs = e21cJSONListPointer(e21cMerge(e21cJSONList(state.DigestIDs), e21cFindingIDs(withAction)))
		if err := model.Save(ctx, state); err != nil {
			return outcome{}, fmt.Errorf("save the notification state of %s %d: %w", owner.MorphType, e21cOwnerID(owner), err)
		}

		return outcome{alert: alert, held: held}, nil
	})
	if err != nil {
		return err
	}
	if len(result.alert) > 0 {
		team, err := model.Find[models.Team](ctx, teamID)
		if err == nil {
			_ = E21cNotifyExploited(ctx, &team, owner, result.alert)
		}
	}
	keys := make([]int64, 0, len(result.held))
	for scanID := range result.held {
		keys = append(keys, scanID)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	if dispatchAlert != nil {
		for _, scanID := range keys {
			var scannedAt *time.Time
			if value := result.held[scanID]; value != nil {
				copied := *value
				scannedAt = &copied
			}
			if err := dispatchAlert(ctx, scanID, scannedAt); err != nil {
				return err
			}
		}
	}

	return nil
}

func alertFindings(entries []E21cSignalEntry) []Finding {
	result := make([]Finding, 0, len(entries))
	for _, entry := range entries {
		result = append(result, entry.Finding)
	}

	return result
}

// E21cReevaluate is ScanNotifications::reevaluate.
func E21cReevaluate(ctx context.Context, scan *models.ImageScan, checkGaveUp bool) {
	_ = E21cAfterScan(ctx, scan, nil, true, checkGaveUp, nil)
}

// E21cDigestPlanFor is ScanNotifications::digestPlan.
func E21cDigestPlanFor(ctx context.Context, owner E21dOwner) (*E21cDigestPlan, error) {
	teamID, err := E21cTeamIDOfOwner(ctx, owner)
	if err != nil {
		return nil, err
	}
	current, err := e21cCurrentState(ctx, owner, nil, nil)
	if err != nil {
		return nil, err
	}
	if teamID == 0 || len(current.Scans) == 0 {
		return nil, nil
	}
	state, err := e21cStateRow(ctx, owner)
	if err != nil {
		return nil, err
	}
	baseline := state == nil || state.IsBaseline
	reported := e21cIDSet(nil)
	if state != nil {
		reported = e21cIDSet(e21cJSONList(state.DigestIDs))
	}
	named := map[string]bool{}
	if state != nil {
		for _, key := range e21cJSONList(state.NotifiedCandidates) {
			named[key] = true
		}
	}
	newFixable := []Finding{}
	if !baseline {
		for _, finding := range current.Fixable {
			if !e21cFindingInIDs(finding, reported) {
				newFixable = append(newFixable, finding)
			}
		}
	}
	newCandidates := []string{}
	if !baseline {
		keys := e21cCandidateKeys(current.Candidates)
		sort.Strings(keys)
		for _, key := range keys {
			if !named[key] {
				newCandidates = append(newCandidates, key)
			}
		}
	}
	signalIDs := map[string]bool{}
	for _, entry := range current.Signal {
		for _, id := range append([]string{entry.Finding.ID}, entry.Finding.Aliases...) {
			signalIDs[strings.ToLower(id)] = true
		}
	}
	newSignalFixable := []Finding{}
	for _, finding := range newFixable {
		if e21cFindingInIDs(finding, signalIDs) {
			newSignalFixable = append(newSignalFixable, finding)
		}
	}
	newSignalCandidates := []string{}
	for _, key := range newCandidates {
		for id := range current.Candidates[key] {
			if signalIDs[id] {
				newSignalCandidates = append(newSignalCandidates, key)

				break
			}
		}
	}
	prunable := false
	if owner.IsApplication() {
		deploying, err := E21cDeploymentRunning(ctx, e21cOwnerID(owner))
		if err != nil {
			return nil, err
		}
		unchecked, err := E21cUncheckedComposeImages(ctx, owner, current.Scans)
		if err != nil {
			return nil, err
		}
		prunable = !deploying && unchecked == 0
	}
	plan := &E21cDigestPlan{
		Baseline:            baseline,
		NewFixable:          newFixable,
		NewSignalFixable:    newSignalFixable,
		NewCandidates:       newCandidates,
		NewSignalCandidates: newSignalCandidates,
		Pending:             current.Pending,
	}
	if state != nil {
		plan.CheckReported = state.CheckReported
		plan.HeldDigests = int(state.HeldDigests)
	}
	mark := E21cDigestMark{
		Baseline:        baseline,
		OwnerType:       owner.MorphType,
		OwnerID:         e21cOwnerID(owner),
		TeamID:          teamID,
		Present:         e21cKeys(current.Present),
		Offered:         e21cCandidateKeys(current.Candidates),
		PruneIDs:        prunable,
		PruneCandidates: prunable && current.CandidatesChecked,
	}
	if state != nil {
		mark.ReadIDs = e21cJSONList(state.NotifiedIDs)
		mark.ReadDigestIDs = e21cJSONList(state.DigestIDs)
		mark.ReadCandidates = e21cJSONList(state.NotifiedCandidates)
	}
	if baseline {
		ids := []string{}
		for _, entry := range current.Signal {
			ids = append(ids, entry.Finding.ID)
		}
		mark.AddIDs = e21cMerge([]string{}, ids)
		digestIDs := []string{}
		for _, finding := range current.Fixable {
			digestIDs = append(digestIDs, finding.ID)
		}
		mark.AddDigestIDs = e21cMerge([]string{}, digestIDs)
		mark.AddCandidates = e21cCandidateKeys(current.Candidates)
	} else {
		mark.AddIDs = e21cFindingIDs(newSignalFixable)
		mark.AddDigestIDs = e21cFindingIDs(newFixable)
		mark.AddCandidates = newCandidates
	}
	plan.Mark = mark

	return plan, nil
}

// E21cApplyDigest is ScanNotifications::applyDigest.
func E21cApplyDigest(ctx context.Context, mark E21cDigestMark) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		state, err := model.Query[models.ImageScanNotificationState]().
			WhereEq("resource_type", mark.OwnerType).
			WhereEq("resource_id", mark.OwnerID).
			First(ctx)
		if err != nil {
			if !e21bIsNotFound(err) {
				return fmt.Errorf("load the notification state of %s %d: %w", mark.OwnerType, mark.OwnerID, err)
			}
			checkReported := false
			if mark.CheckReported != nil {
				checkReported = *mark.CheckReported
			}
			held := 0
			if mark.HeldDigests != nil {
				held = *mark.HeldDigests
			}
			row := models.ImageScanNotificationState{
				ResourceType:       mark.OwnerType,
				ResourceID:         mark.OwnerID,
				TeamID:             mark.TeamID,
				NotifiedIDs:        e21cJSONListPointer(e21cMerge(nil, mark.AddIDs)),
				DigestIDs:          e21cJSONListPointer(e21cMerge(nil, mark.AddDigestIDs)),
				NotifiedCandidates: e21cJSONListPointer(e21cCapCandidates(mark.AddCandidates)),
				CheckReported:      checkReported,
				HeldDigests:        int16(held),
				IsBaseline:         false,
			}

			return model.Create(ctx, &row)
		}
		addIDs, addDigestIDs, addCandidates := mark.AddIDs, mark.AddDigestIDs, mark.AddCandidates
		if mark.Baseline && !state.IsBaseline {
			addIDs, addDigestIDs, addCandidates = []string{}, []string{}, []string{}
		}
		present := e21cIDSet(mark.Present)
		prune := func(stored, add, read []string) []string {
			readSet := e21cIDSet(read)
			merged := e21cMerge(stored, add)
			kept := []string{}
			for _, id := range merged {
				if mark.PruneIDs && readSet[strings.ToLower(id)] && !present[strings.ToLower(id)] {
					continue
				}
				kept = append(kept, id)
			}

			return kept
		}
		offered := e21cIDSet(mark.Offered)
		readCandidates := map[string]bool{}
		for _, key := range mark.ReadCandidates {
			readCandidates[key] = true
		}
		candidates := append(e21cJSONList(state.NotifiedCandidates), addCandidates...)
		keptCandidates := []string{}
		for _, key := range candidates {
			if mark.PruneCandidates && readCandidates[key] && !offered[key] {
				continue
			}
			keptCandidates = append(keptCandidates, key)
		}
		state.IsBaseline = false
		state.NotifiedIDs = e21cJSONListPointer(prune(e21cJSONList(state.NotifiedIDs), addIDs, mark.ReadIDs))
		state.DigestIDs = e21cJSONListPointer(prune(e21cJSONList(state.DigestIDs), addDigestIDs, mark.ReadDigestIDs))
		state.NotifiedCandidates = e21cJSONListPointer(e21cCapCandidates(keptCandidates))
		if mark.CheckReported != nil {
			state.CheckReported = *mark.CheckReported
		}
		if mark.HeldDigests != nil {
			state.HeldDigests = int16(*mark.HeldDigests)
		}

		return model.Save(ctx, &state)
	})
}

// E21cCheckStateFor is ScanNotifications::checkState.
func E21cCheckStateFor(ctx context.Context, scan *models.ImageScan, owner E21dOwner) E21cCheckState {
	scanOwner := E21cScanOwner(owner)
	if !NeedsCandidates(ctx, scan, scanOwner) {
		return E21cCheckState{}
	}
	checkedAt := ""
	if scan.Candidates != nil {
		if value, ok := scan.Candidates.V.(map[string]any); ok {
			checkedAt, _ = value["checked_at"].(string)
		}
	}
	afterScan := false
	if checkedAt != "" && scan.ScannedAt != nil {
		if moment, err := time.Parse(time.RFC3339, checkedAt); err == nil {
			afterScan = !moment.Before(scan.ScannedAt.UTC().Truncate(time.Second))
		}
	}

	return E21cCheckState{
		Outstanding: !afterScan && !e21cFresh(ctx, scan, scanOwner),
		Incomplete:  !afterScan || !E21dVersionsChecked(scan, owner, false),
	}
}

// E21cVersionCheckPending is ScanNotifications::versionCheckPending.
func E21cVersionCheckPending(ctx context.Context, scan *models.ImageScan, owner E21dOwner) bool {
	created := scan.CreatedAt
	if created == nil {
		created = scan.ScannedAt
	}
	checked := ""
	if scan.Candidates != nil {
		if value, ok := scan.Candidates.V.(map[string]any); ok {
			checked, _ = value["checked_at"].(string)
		}
	}

	return created != nil && created.After(E21cNow(ctx).Add(-E21cDigestPendingHours*time.Hour)) &&
		checked == "" && NeedsCandidates(ctx, scan, E21cScanOwner(owner))
}

// E21cBetterCandidates is ScanNotifications::betterCandidates.
func E21cBetterCandidates(ctx context.Context, scan *models.ImageScan, owner E21dOwner) map[string]map[string]bool {
	result := map[string]map[string]bool{}
	if e21cOwnerID(owner) == 0 {
		return result
	}
	scanOwner := E21cScanOwner(owner)
	if blocked, err := e21bBlockedReason(ctx, scan, scanOwner); err == nil && blocked == nil {
		for _, entry := range scan.UpdateCandidates() {
			kind, _ := entry["kind"].(string)
			if kind != "line" && kind != "same_tag" {
				continue
			}
			ref, _ := entry["ref"].(string)
			digest, _ := entry["digest"].(string)
			fixed, _ := entry["fixed_ids"].([]any)
			ids := []string{}
			for _, value := range fixed {
				if text, ok := value.(string); ok {
					ids = append(ids, text)
				}
			}
			result[ref+"@"+digest] = e21cIDSet(ids)
		}
	}
	if base := e21dBetterBase(scan); base != nil {
		ids := []string{}
		if raw, ok := base.Entry["fixed_ids"].([]any); ok {
			for _, value := range raw {
				if text, ok := value.(string); ok {
					ids = append(ids, text)
				}
			}
		}
		result["base:"+base.To] = e21cIDSet(ids)
	}

	return result
}

// E21cDigestLink is ScanNotifications::link.
func E21cDigestLink(ctx context.Context, owner E21dOwner, baseURL string) *string {
	path := E21cVulnerabilitiesPath(ctx, owner)
	if path == "" {
		return nil
	}
	value := strings.TrimRight(baseURL, "/") + path

	return &value
}

func e21cCurrentState(ctx context.Context, owner E21dOwner, only []models.ImageScan, released *int64) (E21cCurrentState, error) {
	scans := only
	if scans == nil {
		var err error
		scans, err = E21cCurrentFor(ctx, owner)
		if err != nil {
			return E21cCurrentState{}, err
		}
	}
	rules, err := E21cRulesFor(ctx, owner)
	if err != nil {
		return E21cCurrentState{}, err
	}
	state := E21cCurrentState{
		Scans:             scans,
		Signal:            []E21cSignalEntry{},
		Fixable:           []Finding{},
		Candidates:        map[string]map[string]bool{},
		Present:           map[string]bool{},
		CandidatesChecked: true,
	}
	for index := range scans {
		scan := &scans[index]
		actions := E21dActionsForScan(scan, owner, rules)
		state.Pending = state.Pending || E21cVersionCheckPending(ctx, scan, owner)
		var check *E21cCheckState
		for _, finding := range E21dFindings(scan) {
			for _, id := range append([]string{finding.ID}, finding.Aliases...) {
				state.Present[strings.ToLower(id)] = true
			}
			if !IsRelevant(finding, rules) {
				continue
			}
			var action *SecurityAction
			if actionIndex, ok := actions.ByFinding[finding.ID]; ok && actionIndex < len(actions.Actions) {
				value := actions.Actions[actionIndex]
				action = &value
			}
			if action != nil {
				state.Fixable = append(state.Fixable, finding)
			}
			if ExploitSignal(finding) == nil {
				continue
			}
			if check == nil {
				value := E21cCheckStateFor(ctx, scan, owner)
				check = &value
			}
			waits := action == nil || action.Type == SecurityActionUpdateImage ||
				action.Type == SecurityActionPullLatest || action.Type == SecurityActionChangeBase
			held := waits && check.Outstanding && (released == nil || scan.ID != *released) &&
				scan.ScannedAt != nil && scan.ScannedAt.After(E21cNow(ctx).Add(-E21cAlertHoldMinutes*time.Minute))
			state.Signal = append(state.Signal, E21cSignalEntry{
				Finding:    finding,
				Action:     action,
				Held:       held,
				Incomplete: check.Incomplete,
				ScanID:     scan.ID,
				ScannedAt:  scan.ScannedAt,
			})
		}
		for key, ids := range E21cBetterCandidates(ctx, scan, owner) {
			state.Candidates[key] = ids
		}
		status := scan.CandidateStatus()
		baseStatus := ""
		if scan.Candidates != nil {
			if value, ok := scan.Candidates.V.(map[string]any); ok {
				if base, ok := value["base"].(map[string]any); ok {
					baseStatus, _ = base["status"].(string)
				}
			}
		}
		if (status != nil && *status == "failed") || baseStatus == "failed" || (status == nil && NeedsCandidates(ctx, scan, E21cScanOwner(owner))) {
			state.CandidatesChecked = false
		}
	}

	return state, nil
}

func e21cStateRow(ctx context.Context, owner E21dOwner) (*models.ImageScanNotificationState, error) {
	row, err := model.Query[models.ImageScanNotificationState]().
		WhereEq("resource_type", owner.MorphType).
		WhereEq("resource_id", e21cOwnerID(owner)).
		First(ctx)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the notification state of %s %d: %w", owner.MorphType, e21cOwnerID(owner), err)
	}

	return &row, nil
}

func e21cCreateState(ctx context.Context, owner E21dOwner, teamID int64, current E21cCurrentState, deploymentID *int64) error {
	ids := []string{}
	for _, entry := range current.Signal {
		ids = append(ids, entry.Finding.ID)
	}
	digestIDs := []string{}
	for _, finding := range current.Fixable {
		digestIDs = append(digestIDs, finding.ID)
	}
	row := models.ImageScanNotificationState{
		ResourceType:              owner.MorphType,
		ResourceID:                e21cOwnerID(owner),
		TeamID:                    teamID,
		NotifiedIDs:               e21cJSONListPointer(e21cMerge(nil, ids)),
		DigestIDs:                 e21cJSONListPointer(e21cMerge(nil, digestIDs)),
		NotifiedCandidates:        e21cJSONListPointer(e21cCapCandidates(e21cCandidateKeys(current.Candidates))),
		IsBaseline:                true,
		BaselineDeploymentQueueID: deploymentID,
	}

	return model.Create(ctx, &row)
}

func e21cExtendsBaseline(ctx context.Context, state *models.ImageScanNotificationState, deploymentID *int64, explicit bool) bool {
	if deploymentID == nil || state.BaselineDeploymentQueueID == nil || *deploymentID != *state.BaselineDeploymentQueueID {
		return false
	}

	return explicit || (state.CreatedAt != nil && state.CreatedAt.After(E21cNow(ctx).Add(-E21cBaselineRescanHours*time.Hour)))
}

// E21cTeamIDOfOwner is ScanNotifications::teamId.
func E21cTeamIDOfOwner(ctx context.Context, owner E21dOwner) (int64, error) {
	environmentID, err := e21cOwnerEnvironmentID(ctx, owner)
	if err != nil || environmentID == 0 {
		return 0, err
	}

	return E21cTeamIDOfEnvironment(ctx, environmentID)
}

// E21cPageResource is ScanNotifications::pageResource: the service of a
// service member, else the owner.
func E21cPageResource(ctx context.Context, owner E21dOwner) (E21dOwner, error) {
	if owner.IsServiceMember() && owner.ServiceID != nil {
		service, err := model.Find[models.Service](ctx, *owner.ServiceID)
		if err != nil {
			return owner, nil
		}

		return E21cOwnerOf(ctx, &service)
	}

	return owner, nil
}

func e21cJSONListPointer(values []string) *db.JSON[[]string] {
	encoded := db.NewJSON(values)

	return &encoded
}

func e21cMerge(existing, add []string) []string {
	result := make([]string, 0, len(existing)+len(add))
	seen := map[string]bool{}
	for _, value := range append(append([]string{}, existing...), add...) {
		if seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}

	return result
}

func e21cCapCandidates(values []string) []string {
	reversed := make([]string, 0, len(values))
	seen := map[string]bool{}
	for index := len(values) - 1; index >= 0; index-- {
		if seen[values[index]] {
			continue
		}
		seen[values[index]] = true
		reversed = append(reversed, values[index])
	}
	for left, right := 0, len(reversed)-1; left < right; left, right = left+1, right-1 {
		reversed[left], reversed[right] = reversed[right], reversed[left]
	}
	if len(reversed) > E21cMaxNotifiedCandidates {
		reversed = reversed[len(reversed)-E21cMaxNotifiedCandidates:]
	}

	return reversed
}

func e21cIDSet(values []string) map[string]bool {
	set := map[string]bool{}
	for _, value := range values {
		set[strings.ToLower(value)] = true
	}

	return set
}

func e21cFindingInIDs(finding Finding, set map[string]bool) bool {
	for _, id := range append([]string{finding.ID}, finding.Aliases...) {
		if set[strings.ToLower(id)] {
			return true
		}
	}

	return false
}

func e21cFindingIDs(findings []Finding) []string {
	result := []string{}
	seen := map[string]bool{}
	for _, finding := range findings {
		if seen[finding.ID] {
			continue
		}
		seen[finding.ID] = true
		result = append(result, finding.ID)
	}

	return result
}

func e21cCandidateKeys(candidates map[string]map[string]bool) []string {
	keys := make([]string, 0, len(candidates))
	for key := range candidates {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

func e21cKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

// E21cNotifyExploited sends the immediate alert for new exploited problems.
func E21cNotifyExploited(ctx context.Context, team *models.Team, owner E21dOwner, entries []E21cSignalEntry) error {
	count := len(entries)
	exploited := false
	why := []notifications.VulnerabilityWhy{}
	var action *string
	checkIncomplete := false
	for _, entry := range entries {
		if signal := ExploitSignal(entry.Finding); signal != nil && *signal == Exploited {
			exploited = true
		}
		checkIncomplete = checkIncomplete || entry.Incomplete
		if entry.Action != nil && action == nil {
			sentence := entry.Action.Sentence
			action = &sentence
		}
		why = append(why, notifications.VulnerabilityWhy{
			Title:     entry.Finding.Title,
			DisplayID: entry.Finding.DisplayID,
			Score:     entry.Finding.CVSSScore,
			Severity:  entry.Finding.Severity,
			Signal:    signalOrEmpty(ExploitSignal(entry.Finding)),
		})
		if len(why) >= 3 {
			break
		}
	}
	url := E21cDigestLink(ctx, owner, E21cBaseURL(ctx))
	appURL := E21cBaseURL(ctx)

	return notifications.Send(ctx, team, notifications.ExploitedProblemFound{
		ResourceName:    owner.DisplayName(),
		ResourceUUID:    owner.UUID,
		URL:             url,
		Count:           count,
		Exploited:       exploited,
		Action:          action,
		CheckIncomplete: checkIncomplete,
		Why:             why,
		AppURL:          appURL,
	})
}

func signalOrEmpty(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// E21cBaseURL is base_url().
func E21cBaseURL(ctx context.Context) string {
	if value, ok := ctx.Value(e21cBaseURLKey{}).(string); ok && value != "" {
		return value
	}

	return "http://localhost"
}

type e21cBaseURLKey struct{}
