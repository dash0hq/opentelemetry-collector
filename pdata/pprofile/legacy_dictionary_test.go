// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package pprofile

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pprofile/internal/dictrepair"
)

func TestUnmarshalProfilesRepairsLegacyDictionary(t *testing.T) {
	profiles := NewProfiles()
	dict := profiles.Dictionary()
	dict.StringTable().Append("process.executable.build_id.gnu", "samples", "count", "main", "/usr/bin/app")
	mapping := dict.MappingTable().AppendEmpty()
	mapping.SetMemoryStart(4096)
	mapping.SetFilenameStrindex(4)
	dict.FunctionTable().AppendEmpty().SetNameStrindex(3)
	location := dict.LocationTable().AppendEmpty()
	location.SetAddress(0x1234)
	location.Lines().AppendEmpty().SetFunctionIndex(0)
	dict.StackTable().AppendEmpty().LocationIndices().Append(0)
	attr := dict.AttributeTable().AppendEmpty()
	attr.SetKeyStrindex(0)
	attr.Value().SetStr("abc123")
	traceID := pcommon.TraceID{1, 2, 3}
	dict.LinkTable().AppendEmpty().SetTraceID(traceID)

	resourceProfiles := profiles.ResourceProfiles().AppendEmpty()
	resourceProfiles.Resource().Attributes().PutStr("service.name", "checkout")
	profile := resourceProfiles.ScopeProfiles().AppendEmpty().Profiles().AppendEmpty()
	profile.SampleType().SetTypeStrindex(1)
	profile.SampleType().SetUnitStrindex(2)
	sample := profile.Samples().AppendEmpty()
	sample.AttributeIndices().Append(0)
	sample.Values().Append(7)

	marshaler := &ProtoMarshaler{}
	unmarshaler := &ProtoUnmarshaler{}
	t.Run("preserves references", func(t *testing.T) {
		buf, err := marshaler.MarshalProfiles(profiles)
		require.NoError(t, err)
		decoded, err := unmarshaler.UnmarshalProfiles(buf)
		require.NoError(t, err)

		decodedDict := decoded.Dictionary()
		strings := decodedDict.StringTable()
		assert.Empty(t, strings.At(0))
		assert.True(t, decodedDict.MappingTable().At(0).Equal(NewMapping()))

		decodedResource := decoded.ResourceProfiles().At(0)
		decodedProfile := decodedResource.ScopeProfiles().At(0).Profiles().At(0)
		assert.Equal(t, "samples", strings.At(int(decodedProfile.SampleType().TypeStrindex())))
		assert.Equal(t, "count", strings.At(int(decodedProfile.SampleType().UnitStrindex())))

		decodedSample := decodedProfile.Samples().At(0)
		assert.Equal(t, []int64{7}, decodedSample.Values().AsRaw())
		stack := decodedDict.StackTable().At(int(decodedSample.StackIndex()))
		decodedLocation := decodedDict.LocationTable().At(int(stack.LocationIndices().At(0)))
		assert.Equal(t, uint64(0x1234), decodedLocation.Address())
		decodedMapping := decodedDict.MappingTable().At(int(decodedLocation.MappingIndex()))
		assert.Equal(t, uint64(4096), decodedMapping.MemoryStart())
		assert.Equal(t, "/usr/bin/app", strings.At(int(decodedMapping.FilenameStrindex())))
		function := decodedDict.FunctionTable().At(int(decodedLocation.Lines().At(0).FunctionIndex()))
		assert.Equal(t, "main", strings.At(int(function.NameStrindex())))

		decodedAttr := decodedDict.AttributeTable().At(int(decodedSample.AttributeIndices().At(0)))
		assert.Equal(t, "process.executable.build_id.gnu", strings.At(int(decodedAttr.KeyStrindex())))
		assert.Equal(t, "abc123", decodedAttr.Value().Str())
		assert.Equal(t, traceID, decodedDict.LinkTable().At(int(decodedSample.LinkIndex())).TraceID())
		serviceName, ok := decodedResource.Resource().Attributes().Get("service.name")
		require.True(t, ok)
		assert.Equal(t, "checkout", serviceName.Str())
	})

	t.Run("leaves a reference to the original table length out of range", func(t *testing.T) {
		sample.SetStackIndex(int32(dict.StackTable().Len()))
		dictrepair.Repair(profiles.getOrig())
		assert.GreaterOrEqual(t, int(sample.StackIndex()), dict.StackTable().Len())
		assert.Equal(t, "/usr/bin/app", dict.StringTable().At(int(mapping.FilenameStrindex())))
		assert.Equal(t, "process.executable.build_id.gnu", dict.StringTable().At(0))
	})
}
