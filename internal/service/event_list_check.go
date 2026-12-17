package service

import (
	"encoding/json"

	"github.com/nbd-wtf/go-nostr"
	"go.uber.org/zap/zapcore"
	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Group-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Group-Service/internal/pkg/logmask"
)

// Check of the client-supplied eventList.
//
// The group service writes the eventList of a request straight into the relay's event table and broadcasts it; the
// relay's own ingest checks (id, signature, permissions) do not run on that path. Every client puts only group
// notifications there: kind 1059 gift wraps (NIP-59), signed with a one-time random key and addressed (p tag) to a
// generation of the group key (the current one, or the new one written by the same request). So every event is checked
// against that design:
//   - at most EventListMaxCount events, each at most EventListMaxEventBytes of JSON;
//   - kind == 1059;
//   - the id matches the recomputed id and the signature is valid;
//   - there is at least one p tag and every p tag is a group key public key recorded in the change log of this group
//     (including a new generation written earlier in the same transaction).
//
// The pubkey of a gift wrap is a one-time key, so by design it cannot be bound to the caller; the real author is inside
// the encrypted seal and is verified by the receiving clients.
// Basic.EventListCheckMode selects the mode: off = no check; report = log only; enforce = reject the request.

// eventListProblem is one rejected event (Index -1 marks a problem of the whole list, such as too many events)
type eventListProblem struct {
	Index   int
	Kind    int
	EventID string
	Reason  string
}

// checkEventList checks a client eventList and returns the rejected events (empty when all pass).
// groupKeys returns the set of group key public keys of the group; it is called only when a p tag has to be checked, at
// most once, and its error is returned as is.
func checkEventList(eventList []string, groupKeys func() (map[string]struct{}, error)) ([]eventListProblem, error) {
	var problems []eventListProblem
	checked := eventList
	if len(eventList) > constants.EventListMaxCount {
		problems = append(problems, eventListProblem{Index: -1, Reason: "too many events"})
		checked = eventList[:constants.EventListMaxCount]
	}

	var keys map[string]struct{}
	for i, raw := range checked {
		if len(raw) > constants.EventListMaxEventBytes {
			problems = append(problems, eventListProblem{Index: i, Reason: "event too large"})
			continue
		}
		var evt nostr.Event
		if err := json.Unmarshal([]byte(raw), &evt); err != nil {
			problems = append(problems, eventListProblem{Index: i, Reason: "invalid event JSON"})
			continue
		}
		problem := eventListProblem{Index: i, Kind: evt.Kind, EventID: evt.ID}
		if evt.Kind != constants.EventListKindGiftWrap {
			problem.Reason = "kind not allowed"
			problems = append(problems, problem)
			continue
		}
		if !evt.CheckID() {
			problem.Reason = "id does not match the event content"
			problems = append(problems, problem)
			continue
		}
		if ok, err := evt.CheckSignature(); err != nil || !ok {
			problem.Reason = "invalid signature"
			problems = append(problems, problem)
			continue
		}

		recipients := make([]string, 0, 1)
		for _, tag := range evt.Tags {
			if len(tag) >= 2 && tag[0] == "p" {
				recipients = append(recipients, tag[1])
			}
		}
		if len(recipients) == 0 {
			problem.Reason = "no p tag"
			problems = append(problems, problem)
			continue
		}
		if keys == nil {
			var err error
			if keys, err = groupKeys(); err != nil {
				return problems, err
			}
			if keys == nil {
				keys = map[string]struct{}{}
			}
		}
		for _, pk := range recipients {
			if _, ok := keys[pk]; !ok {
				problem.Reason = "p tag is not a key of this group"
				problems = append(problems, problem)
				break
			}
		}
	}
	return problems, nil
}

// checkClientEventList checks a client eventList according to Basic.EventListCheckMode; sendNostrEventList calls it
// before anything is stored or broadcast. In enforce mode a rejected event returns 6400 (the caller's transaction is
// rolled back); in report mode problems are only logged and nil is returned; in off mode nothing is done.
func (s *GroupService) checkClientEventList(apiCtx *apicontext.ApiContext, tx *gorm.DB, eventList []string, groupID string) error {
	mode := s.config.Basic.GetEventListCheckMode()
	if mode == constants.EventListCheckOff || len(eventList) == 0 {
		return nil
	}
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())
	ua := apiCtx.GetUserAgent()

	problems, err := checkEventList(eventList, func() (map[string]struct{}, error) {
		if s.changeLogRepo == nil || tx == nil {
			return map[string]struct{}{}, nil
		}
		genPubkeys, err := s.changeLogRepo.ListGenPubkeysByGroupWithTx(apiCtx, tx, groupID)
		if err != nil {
			return nil, err
		}
		keys := make(map[string]struct{}, len(genPubkeys))
		for _, pk := range genPubkeys {
			keys[pk] = struct{}{}
		}
		return keys, nil
	})
	if err != nil {
		if mode == constants.EventListCheckEnforce {
			logger.Debugf("%s checkClientEventList - failed to load the group key public keys, GroupID: %s: %v",
				constants.LogPrefixService, groupID, log.SafeErr(err))
			return err
		}
		// report: a lookup failure does not affect the request; problems found so far are still logged
		logger.Warnf("%s checkClientEventList - failed to load the group key public keys (report mode, recipient check skipped), GroupID: %s: %s",
			constants.LogPrefixService, groupID, log.SafeErr(err))
	}
	if len(problems) == 0 {
		return nil
	}

	// report mode: the events are stored anyway, so each problem is a WARN for the operator; enforce mode: the request
	// is refused with 6400 (a client error, logged once by the controller), the details are DEBUG
	level := zapcore.DebugLevel
	if mode == constants.EventListCheckReport {
		level = zapcore.WarnLevel
	}
	for _, p := range problems {
		logger.Logf(level, "%s eventList check (%s) - GroupID: %s, Caller: %s, App: %s %s, Count: %d, Index: %d, Kind: %d, EventID: %s, Reason: %s",
			constants.LogPrefixService, mode, groupID, logmask.Pubkey(apiCtx.GetPubkey()), ua.OS, ua.Version,
			len(eventList), p.Index, p.Kind, p.EventID, p.Reason)
	}
	if mode != constants.EventListCheckEnforce {
		return nil
	}
	first := problems[0]
	if first.Index < 0 {
		return xerror.NewfWithField(xerror.RequestParamsError.Code, "eventList", "%s (max %d)", first.Reason, constants.EventListMaxCount)
	}
	return xerror.NewfWithField(xerror.RequestParamsError.Code, "eventList", "event %d rejected: %s", first.Index, first.Reason)
}
