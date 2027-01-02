package manifest

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
)

// ChangeSummary is what a publish changed (AUD-FR-01). Breaking changes can
// break saved panels, alerts or connection settings, because every connection
// follows the published manifest. Security lists changes that affect where
// credentials go or what requests may omit (AUTH-FR-16); revisions published
// before it existed have none.
type ChangeSummary struct {
	Breaking []string `json:"breaking"`
	Security []string `json:"security,omitempty"`
	Changes  []string `json:"changes"`
}

// firstPublish is the summary of a manifest's first published revision.
const firstPublish = "First publish"

// Compare summarizes the change from a published manifest to the next one,
// with the same messages, in the same order, as compareManifests in
// src/shared/manifest.ts. A nil prev is a first publish.
func Compare(prev, next *Manifest) ChangeSummary {
	s := ChangeSummary{Breaking: []string{}, Changes: []string{}}
	if prev == nil {
		s.Changes = append(s.Changes, firstPublish)
		return s
	}
	s.compareQueries(prev.Queries, next.Queries)
	s.compareConnectionFields(prev.Connection.Fields, next.Connection.Fields)
	s.compareAuth(prev.Auth.Types, next.Auth.Types)
	s.compareAPIKey(&prev.Auth, &next.Auth)
	s.compareURL(prev, next)
	if prev.Driver != next.Driver {
		s.breaking("Driver changed (%s → %s): connections point at a database of another kind", orNone(prev.Driver), orNone(next.Driver))
	}
	if prev.Description != next.Description {
		s.change("Description changed")
	}
	return s
}

// Decode reads a stored manifest and migrates it to the current schema
// version without applying the rules, so revisions published under older
// rules can still be compared.
func Decode(raw []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("decoding the manifest: %w", err)
	}
	if err := m.migrate(); err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *ChangeSummary) breaking(format string, args ...any) {
	s.Breaking = append(s.Breaking, fmt.Sprintf(format, args...))
}

func (s *ChangeSummary) change(format string, args ...any) {
	s.Changes = append(s.Changes, fmt.Sprintf(format, args...))
}

func (s *ChangeSummary) compareQueries(prev, next []QueryType) {
	nextByID := lastByKey(next, func(q QueryType) string { return q.ID })
	for _, pq := range prev {
		nq, ok := nextByID[pq.ID]
		if !ok {
			s.breaking("Query %q removed: panels and alerts using it will fail", pq.ID)
			continue
		}
		s.compareQuery(pq, nq)
	}
	prevByID := lastByKey(prev, func(q QueryType) string { return q.ID })
	for _, nq := range next {
		if _, ok := prevByID[nq.ID]; !ok {
			s.change("Query %q added", nq.ID)
		}
	}
}

func (s *ChangeSummary) compareQuery(pq, nq QueryType) {
	id := pq.ID
	nextParams := lastByKey(nq.Params, inputKey)
	for _, p := range pq.Params {
		np, ok := nextParams[p.Key]
		switch {
		case !ok:
			s.breaking("Query %q: param %q removed", id, p.Key)
		case typeOrString(np.Type) != typeOrString(p.Type):
			s.breaking("Query %q: param %q changed from %s to %s", id, p.Key, typeOrString(p.Type), typeOrString(np.Type))
		}
		if ok && np.mustBeSet() && !p.mustBeSet() {
			s.breaking("Query %q: param %q must now be set: saved queries without a value will fail", id, p.Key)
		}
		if ok {
			s.compareRequired(fmt.Sprintf("Query %q: param %q", id, p.Key), p, np)
		}
	}
	prevParams := lastByKey(pq.Params, inputKey)
	for _, p := range nq.Params {
		if _, ok := prevParams[p.Key]; ok {
			continue
		}
		if p.mustBeSet() {
			s.breaking("Query %q: required param %q added: saved queries don't set it and will fail", id, p.Key)
		} else {
			s.change("Query %q: param %q added", id, p.Key)
		}
	}
	nextFields := lastByKey(nq.Frame.Fields, func(f Field) string { return f.Name })
	for _, f := range pq.Frame.Fields {
		nf, ok := nextFields[f.Name]
		switch {
		case !ok:
			s.breaking("Query %q: column %q removed", id, f.Name)
		case typeOrString(nf.Type) != typeOrString(f.Type):
			s.breaking("Query %q: column %q changed from %s to %s", id, f.Name, typeOrString(f.Type), typeOrString(nf.Type))
		case nf.Unit != f.Unit:
			s.change("Query %q: column %q unit changed from %s to %s", id, f.Name, unitOrDetected(f.Unit), unitOrDetected(nf.Unit))
		}
	}
	if !reflect.DeepEqual(pq.Request, nq.Request) {
		s.change("Query %q: request changed", id)
	}
	if pq.SQL != nq.SQL {
		s.change("Query %q: SQL changed", id)
	}
	if from, to := pq.ResultFormat(), nq.ResultFormat(); from != to {
		s.breaking("Query %q: format changed from %s to %s: panels built on its columns may break", id, from, to)
	}
}

func (s *ChangeSummary) compareConnectionFields(prev, next []Input) {
	prevByKey := lastByKey(prev, inputKey)
	for _, f := range next {
		pf, ok := prevByKey[f.Key]
		switch {
		case !ok && f.mustBeSet():
			s.breaking("Required connection field %q added: connections fail until it is set", f.Key)
		case !ok:
			s.change("Connection field %q added", f.Key)
		case typeOrString(pf.Type) != typeOrString(f.Type):
			s.breaking("Connection field %q changed from %s to %s: existing values may not fit", f.Key, typeOrString(pf.Type), typeOrString(f.Type))
		}
		if ok && f.mustBeSet() && !pf.mustBeSet() {
			s.breaking("Connection field %q must now be set: connections without a value will fail", f.Key)
		}
		if ok {
			s.compareRequired(fmt.Sprintf("Connection field %q", f.Key), pf, f)
		}
		s.comparePlacement(f.Key, pf.Placement, f.Placement)
	}
	nextByKey := lastByKey(next, inputKey)
	seen := map[string]bool{}
	for _, f := range prev {
		if seen[f.Key] {
			continue
		}
		seen[f.Key] = true
		if _, ok := nextByKey[f.Key]; !ok {
			s.breaking("Connection field %q removed: values saved in connections are ignored", f.Key)
		}
	}
}

// comparePlacement lists the positions a secret field gains or loses
// (AUTH-FR-16). A query parameter puts the secret in URLs and access logs.
func (s *ChangeSummary) comparePlacement(key string, prev, next *Placement) {
	before, after := prev.positions(), next.positions()
	for _, p := range before {
		if !next.names(p) {
			s.breaking("Connection field %q: secret can no longer be sent in %s", key, p)
		}
	}
	for _, p := range after {
		if prev.names(p) {
			continue
		}
		message := fmt.Sprintf("Connection field %q: secret can now be sent in %s", key, p)
		if p.Kind == PositionQuery {
			s.security(message)
		} else {
			s.Changes = append(s.Changes, message)
		}
	}
}

func (s *ChangeSummary) compareAuth(prev, next []string) {
	if len(next) == 0 {
		next = []string{AuthNone}
	}
	for _, a := range prev {
		if a != AuthNone && !slices.Contains(next, a) {
			s.breaking("Auth type %q removed: connections using it stop authenticating", a)
		}
	}
}

// compareURL lists a changed base URL: security-relevant when connections send
// their credentials to another destination.
func (s *ChangeSummary) compareURL(prev, next *Manifest) {
	from, to := prev.URLType(), next.URLType()
	if from == to && urlValue(prev) == urlValue(next) {
		return
	}
	message := fmt.Sprintf("Base URL changed (%s → %s", from, to)
	if v := urlValue(next); v != "" {
		message += ": " + v
	}
	message += ")"
	switch {
	case from != to:
		s.Breaking = append(s.Breaking, message)
	case next.offersCredential() && urlDestination(urlValue(prev)) != urlDestination(urlValue(next)):
		s.security(message)
	default:
		s.Changes = append(s.Changes, message)
	}
}

func urlValue(m *Manifest) string {
	if m.URL == nil {
		return ""
	}
	return m.URL.Value
}

func inputKey(i Input) string { return i.Key }

// mustBeSet reports whether every saved query or connection must set the
// input itself: it is required and has no default (REG-FR-18).
func (i Input) mustBeSet() bool {
	if !i.Required || i.Default == nil || i.Default == "" {
		return i.Required
	}
	list, ok := i.Default.([]any)
	return ok && len(list) == 0
}

// typeOrString is an input's or a column's type; string when it declares none.
func typeOrString(t string) string {
	if t == "" {
		return "string"
	}
	return t
}

// unitOrDetected names a time field's epoch unit; "detected" when it has none (HTTP-FR-11).
func unitOrDetected(u string) string {
	if u == "" {
		return "detected"
	}
	return u
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// lastByKey indexes items by key; a later item wins, as in a JavaScript Map
// built from the list.
func lastByKey[T any](items []T, key func(T) string) map[string]T {
	out := make(map[string]T, len(items))
	for _, it := range items {
		out[key(it)] = it
	}
	return out
}
