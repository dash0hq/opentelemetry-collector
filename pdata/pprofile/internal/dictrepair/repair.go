// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package dictrepair normalizes dictionaries from legacy OTLP profiles senders.
package dictrepair // import "go.opentelemetry.io/collector/pdata/pprofile/internal/dictrepair"

import "go.opentelemetry.io/collector/pdata/internal"

// Repair gives each dictionary table a zero entry while preserving what its
// references resolve to. The request must still be validated after repair.
func Repair(request *internal.ExportProfilesServiceRequest) {
	dict := &request.Dictionary
	moves := tableMoves{
		mapping:   tableMove(dict.MappingTable, isZeroMapping),
		location:  tableMove(dict.LocationTable, isZeroLocation),
		function:  tableMove(dict.FunctionTable, isZeroFunction),
		link:      tableMove(dict.LinkTable, isZeroLink),
		str:       tableMove(dict.StringTable, func(s string) bool { return s == "" }),
		attribute: tableMove(dict.AttributeTable, isZeroKeyValueAndUnit),
		stack:     tableMove(dict.StackTable, isZeroStack),
	}
	if moves == (tableMoves{}) {
		return
	}

	// A previously out-of-range reference must not become valid when an
	// entry is appended at that index. Leave the original request for the
	// validator to reject if any such reference exists.
	hasMoves := max(moves.mapping, moves.location, moves.function, moves.link, moves.str, moves.attribute, moves.stack) > 0
	if hasMoves {
		check := referenceVisitor{moves: moves, checking: true}
		check.visit(request)
		if check.collision {
			return
		}
	}

	dict.MappingTable = repairTable(dict.MappingTable, moves.mapping, internal.NewMapping)
	dict.LocationTable = repairTable(dict.LocationTable, moves.location, internal.NewLocation)
	dict.FunctionTable = repairTable(dict.FunctionTable, moves.function, internal.NewFunction)
	dict.LinkTable = repairTable(dict.LinkTable, moves.link, internal.NewLink)
	dict.StringTable = repairTable(dict.StringTable, moves.str, func() string { return "" })
	dict.AttributeTable = repairTable(dict.AttributeTable, moves.attribute, internal.NewKeyValueAndUnit)
	dict.StackTable = repairTable(dict.StackTable, moves.stack, internal.NewStack)

	if hasMoves {
		rewrite := referenceVisitor{moves: moves}
		rewrite.visit(request)
	}
}

// A table's move is -1 when its zero entry is missing, 0 when its head is
// already zero, and the head's destination index when it must be relocated.
type tableMoves struct {
	mapping, location, function, link, str, attribute, stack int
}

func tableMove[T any](table []T, isZero func(T) bool) int {
	if len(table) == 0 {
		return -1
	}
	if isZero(table[0]) {
		return 0
	}
	return len(table)
}

func repairTable[T any](table []T, move int, newZero func() T) []T {
	switch {
	case move < 0:
		return append(table, newZero())
	case move > 0:
		table = append(table, table[0])
		table[0] = newZero()
	}
	return table
}

// Keep these predicates in sync with pdata/internal/otlp/profiles_validate.go.
func isZeroMapping(m *internal.Mapping) bool {
	return len(m.AttributeIndices) == 0 && m.MemoryStart == 0 && m.MemoryLimit == 0 &&
		m.FileOffset == 0 && m.FilenameStrindex == 0
}

func isZeroLocation(l *internal.Location) bool {
	return len(l.Lines) == 0 && len(l.AttributeIndices) == 0 && l.Address == 0 && l.MappingIndex == 0
}

func isZeroFunction(f *internal.Function) bool {
	return *f == internal.Function{}
}

func isZeroLink(l *internal.Link) bool {
	return l.TraceId == internal.TraceID{} && l.SpanId == internal.SpanID{}
}

func isZeroKeyValueAndUnit(kv *internal.KeyValueAndUnit) bool {
	return kv.KeyStrindex == 0 && kv.UnitStrindex == 0 && kv.Value.Value == nil
}

func isZeroStack(s *internal.Stack) bool {
	return len(s.LocationIndices) == 0
}

type referenceVisitor struct {
	moves     tableMoves
	checking  bool
	collision bool
}

// tableEntries skips the zero entry. Before repair, a head being moved is
// still at index zero and must be checked along with the other real entries.
func tableEntries[T any](table []T, includeHead bool) []T {
	if includeHead || len(table) == 0 {
		return table
	}
	return table[1:]
}

func (v *referenceVisitor) index(index *int32, move int) {
	if move <= 0 {
		return
	}
	if v.checking {
		v.collision = v.collision || int(*index) == move
	} else if *index == 0 {
		*index = int32(move)
	}
}

func (v *referenceVisitor) indices(indices []int32, move int) {
	if move > 0 {
		for i := range indices {
			v.index(&indices[i], move)
		}
	}
}

func (v *referenceVisitor) visit(request *internal.ExportProfilesServiceRequest) {
	v.visitDictionary(&request.Dictionary)
	for _, resource := range request.ResourceProfiles {
		v.visitKeyValues(resource.Resource.Attributes)
		for _, scope := range resource.ScopeProfiles {
			v.visitKeyValues(scope.Scope.Attributes)
			for _, profile := range scope.Profiles {
				v.visitProfile(profile)
			}
		}
	}
}

func (v *referenceVisitor) visitDictionary(dict *internal.ProfilesDictionary) {
	for _, mapping := range tableEntries(dict.MappingTable, v.checking && v.moves.mapping > 0) {
		v.index(&mapping.FilenameStrindex, v.moves.str)
		v.indices(mapping.AttributeIndices, v.moves.attribute)
	}
	for _, location := range tableEntries(dict.LocationTable, v.checking && v.moves.location > 0) {
		v.index(&location.MappingIndex, v.moves.mapping)
		v.indices(location.AttributeIndices, v.moves.attribute)
		for _, line := range location.Lines {
			v.index(&line.FunctionIndex, v.moves.function)
		}
	}
	for _, function := range tableEntries(dict.FunctionTable, v.checking && v.moves.function > 0) {
		v.index(&function.NameStrindex, v.moves.str)
		v.index(&function.SystemNameStrindex, v.moves.str)
		v.index(&function.FilenameStrindex, v.moves.str)
	}
	for _, attribute := range tableEntries(dict.AttributeTable, v.checking && v.moves.attribute > 0) {
		v.index(&attribute.KeyStrindex, v.moves.str)
		v.index(&attribute.UnitStrindex, v.moves.str)
		v.visitAnyValue(&attribute.Value)
	}
	for _, stack := range tableEntries(dict.StackTable, v.checking && v.moves.stack > 0) {
		v.indices(stack.LocationIndices, v.moves.location)
	}
}

func (v *referenceVisitor) visitProfile(profile *internal.Profile) {
	v.index(&profile.SampleType.TypeStrindex, v.moves.str)
	v.index(&profile.SampleType.UnitStrindex, v.moves.str)
	v.index(&profile.PeriodType.TypeStrindex, v.moves.str)
	v.index(&profile.PeriodType.UnitStrindex, v.moves.str)
	v.indices(profile.AttributeIndices, v.moves.attribute)
	for _, sample := range profile.Samples {
		v.index(&sample.StackIndex, v.moves.stack)
		v.index(&sample.LinkIndex, v.moves.link)
		v.indices(sample.AttributeIndices, v.moves.attribute)
	}
}

func (v *referenceVisitor) visitKeyValues(keyValues []internal.KeyValue) {
	if v.moves.str <= 0 {
		return
	}
	for i := range keyValues {
		kv := &keyValues[i]
		// A zero key index selects the inline key. Only check keys for
		// collisions, since none of their indices should be rewritten.
		if v.checking && int(kv.KeyStrindex) == v.moves.str {
			v.collision = true
		}
		v.visitAnyValue(&kv.Value)
	}
}

func (v *referenceVisitor) visitAnyValue(value *internal.AnyValue) {
	if v.moves.str <= 0 {
		return
	}
	switch ref := value.Value.(type) {
	case *internal.AnyValue_StringValueStrindex:
		if ref != nil {
			v.index(&ref.StringValueStrindex, v.moves.str)
		}
	case *internal.AnyValue_KvlistValue:
		if ref != nil && ref.KvlistValue != nil {
			v.visitKeyValues(ref.KvlistValue.Values)
		}
	case *internal.AnyValue_ArrayValue:
		if ref != nil && ref.ArrayValue != nil {
			for i := range ref.ArrayValue.Values {
				v.visitAnyValue(&ref.ArrayValue.Values[i])
			}
		}
	}
}
