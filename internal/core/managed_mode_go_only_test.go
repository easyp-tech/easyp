package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

func TestGoPackageOnlyPreservesOtherOptions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name             string
		enabled, disable bool
	}{
		{name: "point option"}, {name: "explicit managed mode", enabled: true}, {name: "Go option disabled", disable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			file := &descriptorpb.FileDescriptorProto{Name: proto.String("demo/v1/item.proto"), Package: proto.String("demo.v1"), Options: &descriptorpb.FileOptions{
				GoPackage: proto.String("example.com/original;demov1"), JavaPackage: proto.String("original.java"), JavaMultipleFiles: proto.Bool(false), CcEnableArenas: proto.Bool(false),
			}, MessageType: []*descriptorpb.DescriptorProto{{Name: proto.String("Item"), Field: []*descriptorpb.FieldDescriptorProto{{Name: proto.String("value"), Number: proto.Int32(1), Type: descriptorpb.FieldDescriptorProto_TYPE_INT64.Enum(), Options: &descriptorpb.FieldOptions{Jstype: descriptorpb.FieldOptions_JS_NUMBER.Enum()}}}}}}
			before := proto.Clone(file).(*descriptorpb.FileDescriptorProto)
			cfg := ManagedModeConfig{Enabled: tt.enabled, GoPackageOnly: !tt.enabled, Override: []ManagedOverrideRule{
				{FileOption: FileOptionGoPackagePrefix, Value: "example.com/new"}, {FileOption: FileOptionJavaPackage, Value: "explicit.java"}, {FieldOption: FieldOptionJsType, Value: "JS_STRING"},
			}}
			if tt.disable {
				cfg.Disable = []ManagedDisableRule{{FileOption: FileOptionGoPackage}}
			}
			require.NoError(t, ApplyManagedMode([]*descriptorpb.FileDescriptorProto{file}, cfg, nil))
			if tt.disable {
				assert.True(t, proto.Equal(before, file))
				return
			}
			assert.Equal(t, "example.com/new/demo/v1;demov1", file.GetOptions().GetGoPackage())
			if tt.enabled {
				assert.Equal(t, "explicit.java", file.GetOptions().GetJavaPackage())
				assert.True(t, file.GetOptions().GetJavaMultipleFiles())
				assert.Equal(t, descriptorpb.FieldOptions_JS_STRING, file.MessageType[0].Field[0].GetOptions().GetJstype())
				return
			}
			file.Options.GoPackage = before.Options.GoPackage
			assert.True(t, proto.Equal(before, file), "non-Go options changed")
		})
	}
}

func TestApplyManagedModeSkipsWellKnownTypes(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name          string
		enabled       bool
		goPackageOnly bool
	}{
		{name: "go package prefix only", goPackageOnly: true},
		{name: "full managed mode", enabled: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			wkt := &descriptorpb.FileDescriptorProto{
				Name:    proto.String("google/protobuf/timestamp.proto"),
				Package: proto.String("google.protobuf"),
				Options: &descriptorpb.FileOptions{
					GoPackage:       proto.String("google.golang.org/protobuf/types/known/timestamppb"),
					JavaPackage:     proto.String("com.google.protobuf"),
					CsharpNamespace: proto.String("Google.Protobuf.WellKnownTypes"),
				},
				MessageType: []*descriptorpb.DescriptorProto{{
					Name: proto.String("Timestamp"),
					Field: []*descriptorpb.FieldDescriptorProto{{
						Name:   proto.String("seconds"),
						Number: proto.Int32(1),
						Type:   descriptorpb.FieldDescriptorProto_TYPE_INT64.Enum(),
					}},
				}},
			}
			user := &descriptorpb.FileDescriptorProto{
				Name:    proto.String("api/v1/event.proto"),
				Package: proto.String("api.v1"),
				Options: &descriptorpb.FileOptions{},
			}
			beforeWKT := proto.Clone(wkt).(*descriptorpb.FileDescriptorProto)
			cfg := ManagedModeConfig{
				Enabled:       tt.enabled,
				GoPackageOnly: tt.goPackageOnly,
				Override: []ManagedOverrideRule{
					{FileOption: FileOptionGoPackagePrefix, Value: "github.com/acme/gen"},
					{FileOption: FileOptionJavaPackage, Value: "com.acme.override"},
					{FileOption: FileOptionCsharpNamespace, Value: "Acme.Override"},
					{FieldOption: FieldOptionJsType, Value: "JS_STRING"},
				},
			}

			require.NoError(t, ApplyManagedMode([]*descriptorpb.FileDescriptorProto{wkt, user}, cfg, nil))
			assert.True(t, proto.Equal(beforeWKT, wkt), "well-known type descriptor must not be rewritten by managed mode")
			assert.Equal(t, "github.com/acme/gen/api/v1;apiv1", user.GetOptions().GetGoPackage())
		})
	}
}

func TestPrepareGenerationPreservesWKTGoPackageWithPackagePrefix(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name          string
		enabled       bool
		goPackageOnly bool
	}{
		{name: "options.go.package_prefix", goPackageOnly: true},
		{name: "managed go_package_prefix", enabled: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeGenerationSources(t, root, map[string]string{
				"api/v1/event.proto": `syntax = "proto3";
package api.v1;
import "google/protobuf/timestamp.proto";
message Event {
  google.protobuf.Timestamp created_at = 1;
}
`,
			})
			app := testCoreWithPlugins(nil, nil)
			app.managedMode = ManagedModeConfig{
				Enabled:       tt.enabled,
				GoPackageOnly: tt.goPackageOnly,
				Override: []ManagedOverrideRule{{
					FileOption: FileOptionGoPackagePrefix,
					Value:      "github.com/acme/gen",
				}},
			}

			plan, err := app.PrepareGeneration(t.Context(), root)
			require.NoError(t, err)

			byName := make(map[string]*descriptorpb.FileDescriptorProto)
			for _, fd := range plan.Descriptors(true) {
				byName[fd.GetName()] = fd
			}
			require.Contains(t, byName, "google/protobuf/timestamp.proto")
			require.Contains(t, byName, "api/v1/event.proto")
			assert.Equal(t, "google.golang.org/protobuf/types/known/timestamppb", byName["google/protobuf/timestamp.proto"].GetOptions().GetGoPackage())
			assert.Equal(t, "github.com/acme/gen/api/v1;apiv1", byName["api/v1/event.proto"].GetOptions().GetGoPackage())
		})
	}
}
