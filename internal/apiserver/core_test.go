package apiserver

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/registry/rest"
	core "k8s.io/kubernetes/pkg/apis/core"
	configmapstorage "k8s.io/kubernetes/pkg/registry/core/configmap/storage"
	namespacestorage "k8s.io/kubernetes/pkg/registry/core/namespace/storage"
	secretstorage "k8s.io/kubernetes/pkg/registry/core/secret/storage"
	"k8s.io/utils/ptr"
)

func TestCoreAPIGroupInfo(t *testing.T) {
	scheme, err := newScheme()
	if err != nil {
		t.Fatalf("newScheme() error = %v", err)
	}

	storage := map[string]rest.Storage{
		"namespaces":          &namespacestorage.REST{},
		"namespaces/status":   &namespacestorage.StatusREST{},
		"namespaces/finalize": &namespacestorage.FinalizeREST{},
		"configmaps":          &configmapstorage.REST{},
		"secrets":             &secretstorage.REST{},
	}
	codecs := serializer.NewCodecFactory(scheme)
	info := coreAPIGroupInfo(scheme, codecs, storage)
	if info.Scheme != scheme {
		t.Errorf("coreAPIGroupInfo() scheme = %p, want %p", info.Scheme, scheme)
	}

	if len(info.PrioritizedVersions) != 1 || info.PrioritizedVersions[0] != corev1.SchemeGroupVersion {
		t.Errorf("coreAPIGroupInfo() versions = %v, want [%s]", info.PrioritizedVersions, corev1.SchemeGroupVersion)
	}

	versionedStorage := info.VersionedResourcesStorageMap[corev1.SchemeGroupVersion.Version]
	if len(info.VersionedResourcesStorageMap) != 1 || len(versionedStorage) != len(storage) {
		t.Errorf("coreAPIGroupInfo() storage = %v, want only supported core/v1 storage", info.VersionedResourcesStorageMap)
	}

	for name, want := range storage {
		if got := versionedStorage[name]; got != want {
			t.Errorf("coreAPIGroupInfo() storage[%q] = %v, want %v", name, got, want)
		}
	}

	for _, resource := range []string{"pods", "services"} {
		if _, installed := versionedStorage[resource]; installed {
			t.Errorf("coreAPIGroupInfo() installs unsupported resource %q", resource)
		}
	}

	values, err := info.ParameterCodec.EncodeParameters(
		&metav1.ListOptions{FieldSelector: "status.phase=Active"},
		corev1.SchemeGroupVersion,
	)
	if err != nil {
		t.Fatalf("coreAPIGroupInfo().ParameterCodec.EncodeParameters() error = %v", err)
	}

	if got := values.Get("fieldSelector"); got != "status.phase=Active" {
		t.Errorf("coreAPIGroupInfo() fieldSelector = %q, want status.phase=Active", got)
	}
}

func TestConfigMapCodecRoundTrip(t *testing.T) {
	scheme, err := newScheme()
	if err != nil {
		t.Fatalf("newScheme() error = %v", err)
	}

	original := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "team-a", Name: "runtime", ResourceVersion: "17",
			Labels: map[string]string{"owner": "platform"},
		},
		Immutable:  ptr.To(true),
		Data:       map[string]string{"config.json": "配置"},
		BinaryData: map[string][]byte{"bytes": {0, 255}},
	}
	internal := &core.ConfigMap{}
	if err := scheme.Convert(original, internal, nil); err != nil {
		t.Fatalf("Scheme.Convert(ConfigMap to internal) error = %v", err)
	}

	codec := serializer.NewCodecFactory(scheme).LegacyCodec(corev1.SchemeGroupVersion)
	data, err := runtime.Encode(codec, internal)
	if err != nil {
		t.Fatalf("Encode(internal ConfigMap) error = %v", err)
	}

	decoded, gvk, err := codec.Decode(data, nil, nil)
	if err != nil {
		t.Fatalf("Decode(ConfigMap) error = %v", err)
	}

	if want := corev1.SchemeGroupVersion.WithKind("ConfigMap"); gvk == nil || *gvk != want {
		t.Errorf("Decode(ConfigMap) GVK = %v, want %s", gvk, want)
	}

	roundTripped := &corev1.ConfigMap{}
	if err := scheme.Convert(decoded, roundTripped, nil); err != nil {
		t.Fatalf("Scheme.Convert(decoded ConfigMap to v1) error = %v", err)
	}

	if diff := cmp.Diff(original, roundTripped); diff != "" {
		t.Errorf("ConfigMap round trip mismatch (-want +got):\n%s", diff)
	}
}

func TestConfigMapListConversionAndDeepCopy(t *testing.T) {
	scheme, err := newScheme()
	if err != nil {
		t.Fatalf("newScheme() error = %v", err)
	}

	original := &corev1.ConfigMapList{
		ListMeta: metav1.ListMeta{ResourceVersion: "17", Continue: "next"},
		Items: []corev1.ConfigMap{{
			ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "runtime", Labels: map[string]string{"owner": "platform"}},
			Immutable:  ptr.To(true),
			Data:       map[string]string{"config.json": "{}"},
			BinaryData: map[string][]byte{"bytes": {0, 255}},
		}},
	}
	before := original.DeepCopy()
	internal := &core.ConfigMapList{}
	if err := scheme.Convert(original, internal, nil); err != nil {
		t.Fatalf("Scheme.Convert(ConfigMapList to internal) error = %v", err)
	}

	roundTripped := &corev1.ConfigMapList{}
	if err := scheme.Convert(internal, roundTripped, nil); err != nil {
		t.Fatalf("Scheme.Convert(ConfigMapList to v1) error = %v", err)
	}

	if diff := cmp.Diff(original, roundTripped); diff != "" {
		t.Errorf("ConfigMapList round trip mismatch (-want +got):\n%s", diff)
	}

	copied := internal.DeepCopy()
	copied.Items[0].Data["config.json"] = "other"
	copied.Items[0].BinaryData["bytes"][0] = 1
	*copied.Items[0].Immutable = false
	copied.Items[0].Labels["owner"] = "other"
	if got := internal.Items[0].Data["config.json"]; got != "{}" {
		t.Errorf("ConfigMapList.DeepCopy() changed original data = %q, want {}", got)
	}

	if got := internal.Items[0].BinaryData["bytes"][0]; got != 0 {
		t.Errorf("ConfigMapList.DeepCopy() changed original binary byte = %d, want 0", got)
	}

	if got := *internal.Items[0].Immutable; !got {
		t.Errorf("ConfigMapList.DeepCopy() changed original immutable = %t, want true", got)
	}

	if got := internal.Items[0].Labels["owner"]; got != "platform" {
		t.Errorf("ConfigMapList.DeepCopy() changed original label = %q, want platform", got)
	}

	if diff := cmp.Diff(before, original); diff != "" {
		t.Errorf("ConfigMapList.DeepCopy() shares mutable input (-want +got):\n%s", diff)
	}
}

func TestConfigMapEmptyDataDefaulting(t *testing.T) {
	scheme, err := newScheme()
	if err != nil {
		t.Fatalf("newScheme() error = %v", err)
	}

	for _, tt := range []struct {
		name string
		data map[string]string
		want map[string]string
	}{
		{name: "absent", want: map[string]string{}},
		{name: "present", data: map[string]string{"config.json": "{}"}, want: map[string]string{"config.json": "{}"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			configMap := &corev1.ConfigMap{Data: tt.data}
			scheme.Default(configMap)
			if diff := cmp.Diff(tt.want, configMap.Data); diff != "" {
				t.Errorf("Scheme.Default(ConfigMap %s) data mismatch (-want +got):\n%s", tt.name, diff)
			}
		})
	}
}
