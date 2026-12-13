package apiserver

import (
	"errors"
	"net"
	"reflect"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/registry/generic"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/kubernetes/pkg/api/legacyscheme"
	coreapi "k8s.io/kubernetes/pkg/apis/core"
	configmapstorage "k8s.io/kubernetes/pkg/registry/core/configmap/storage"
	namespacestorage "k8s.io/kubernetes/pkg/registry/core/namespace/storage"
	secretstorage "k8s.io/kubernetes/pkg/registry/core/secret/storage"
	"k8s.io/utils/ptr"

	coreregistry "github.com/lgc202/ingate/internal/apiserver/registry/core"
	gatewayregistry "github.com/lgc202/ingate/internal/apiserver/registry/gateway"
	"github.com/lgc202/ingate/pkg/apis/gateway"
	"github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type unavailableRESTOptions struct {
	err error
}

type testStorage struct{}

func TestConfigFailureClosesPreparedListener(t *testing.T) {
	options, listener := servingTestOptions(t)
	cause := errors.New("admission initializer unavailable")
	options.RecommendedOptions.ExtraAdmissionInitializers = func(
		*genericapiserver.RecommendedConfig,
	) ([]admission.PluginInitializer, error) {
		return nil, cause
	}

	config, err := options.Config()

	if config != nil || !errors.Is(err, cause) {
		t.Fatalf("Config(failed initializer) = %v/%v, want nil and original cause", config, err)
	}

	if err := listener.SetDeadline(time.Now()); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Config(failed initializer) listener error = %v, want closed listener", err)
	}
}

func TestStorageInstallationFailureClosesPreparedListener(t *testing.T) {
	options, listener := servingTestOptions(t)
	config, err := options.Config()
	if err != nil {
		t.Fatalf("Config(test serving) error = %v, want nil", err)
	}

	cause := errors.New("storage options unavailable")
	config.GenericConfig.RESTOptionsGetter = unavailableRESTOptions{err: cause}

	server, err := config.Complete().New()

	if server != nil || !errors.Is(err, cause) {
		t.Fatalf("New(failed storage) = %v/%v, want nil and original cause", server, err)
	}

	if err := listener.SetDeadline(time.Now()); !errors.Is(err, net.ErrClosed) {
		t.Errorf("New(failed storage) listener error = %v, want closed listener", err)
	}
}

func TestNewScheme(t *testing.T) {
	scheme, err := newScheme()
	if err != nil {
		t.Fatalf("newScheme() error = %v, want nil", err)
	}

	tests := []struct {
		gvk      schema.GroupVersionKind
		wantType reflect.Type
	}{
		{gvk: coreapi.SchemeGroupVersion.WithKind("Namespace"), wantType: reflect.TypeFor[*coreapi.Namespace]()},
		{gvk: coreapi.SchemeGroupVersion.WithKind("NamespaceList"), wantType: reflect.TypeFor[*coreapi.NamespaceList]()},
		{gvk: corev1.SchemeGroupVersion.WithKind("Namespace"), wantType: reflect.TypeFor[*corev1.Namespace]()},
		{gvk: corev1.SchemeGroupVersion.WithKind("NamespaceList"), wantType: reflect.TypeFor[*corev1.NamespaceList]()},
		{gvk: coreapi.SchemeGroupVersion.WithKind("ConfigMap"), wantType: reflect.TypeFor[*coreapi.ConfigMap]()},
		{gvk: coreapi.SchemeGroupVersion.WithKind("ConfigMapList"), wantType: reflect.TypeFor[*coreapi.ConfigMapList]()},
		{gvk: corev1.SchemeGroupVersion.WithKind("ConfigMap"), wantType: reflect.TypeFor[*corev1.ConfigMap]()},
		{gvk: corev1.SchemeGroupVersion.WithKind("ConfigMapList"), wantType: reflect.TypeFor[*corev1.ConfigMapList]()},
		{gvk: gateway.SchemeGroupVersion.WithKind("Gateway"), wantType: reflect.TypeFor[*gateway.Gateway]()},
		{gvk: v1alpha1.SchemeGroupVersion.WithKind("Gateway"), wantType: reflect.TypeFor[*v1alpha1.Gateway]()},
		{gvk: metav1.SchemeGroupVersion.WithKind("Table"), wantType: reflect.TypeFor[*metav1.Table]()},
		{gvk: schema.GroupVersion{Version: "v1"}.WithKind("ListOptions"), wantType: reflect.TypeFor[*metav1.ListOptions]()},
	}

	for _, tt := range tests {
		obj, err := scheme.New(tt.gvk)
		if err != nil {
			t.Errorf("Scheme.New(%s) error = %v, want nil", tt.gvk, err)
			continue
		}

		if got := reflect.TypeOf(obj); got != tt.wantType {
			t.Errorf("Scheme.New(%s) type = %v, want %v", tt.gvk, got, tt.wantType)
		}
	}

	for _, kind := range []string{"Pod", "Secret", "Service"} {
		if gvk := corev1.SchemeGroupVersion.WithKind(kind); !scheme.Recognizes(gvk) {
			t.Errorf("Scheme.Recognizes(%s) = false, want upstream core type registration", gvk)
		}
	}
}

func TestNewSchemeIsolation(t *testing.T) {
	first, err := newScheme()
	if err != nil {
		t.Fatalf("newScheme(first) error = %v", err)
	}

	second, err := newScheme()
	if err != nil {
		t.Fatalf("newScheme(second) error = %v", err)
	}

	if first == second || first == legacyscheme.Scheme || second == legacyscheme.Scheme {
		t.Error("newScheme() reused an instance, want separate private schemes")
	}

	gvk := v1alpha1.SchemeGroupVersion.WithKind("Gateway")
	if !first.Recognizes(gvk) || !second.Recognizes(gvk) {
		t.Errorf("private Scheme recognizes %s = %t/%t, want true/true", gvk, first.Recognizes(gvk), second.Recognizes(gvk))
	}

	if legacyscheme.Scheme.Recognizes(gvk) {
		t.Errorf("upstream global Scheme recognizes %s = true, want no business registration", gvk)
	}
}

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
	info := coreregistry.NewAPIGroupInfo(scheme, codecs, storage)
	if info.Scheme != scheme {
		t.Errorf("core.NewAPIGroupInfo() scheme = %p, want %p", info.Scheme, scheme)
	}

	if len(info.PrioritizedVersions) != 1 || info.PrioritizedVersions[0] != corev1.SchemeGroupVersion {
		t.Errorf("core.NewAPIGroupInfo() versions = %v, want [%s]", info.PrioritizedVersions, corev1.SchemeGroupVersion)
	}

	versionedStorage := info.VersionedResourcesStorageMap[corev1.SchemeGroupVersion.Version]
	if len(info.VersionedResourcesStorageMap) != 1 || len(versionedStorage) != len(storage) {
		t.Errorf("core.NewAPIGroupInfo() storage = %v, want only supported core/v1 storage", info.VersionedResourcesStorageMap)
	}

	for name, want := range storage {
		if got := versionedStorage[name]; got != want {
			t.Errorf("core.NewAPIGroupInfo() storage[%q] = %v, want %v", name, got, want)
		}
	}

	for _, resource := range []string{"pods", "services"} {
		if _, installed := versionedStorage[resource]; installed {
			t.Errorf("core.NewAPIGroupInfo() installs unsupported resource %q", resource)
		}
	}

	values, err := info.ParameterCodec.EncodeParameters(
		&metav1.ListOptions{FieldSelector: "status.phase=Active"},
		corev1.SchemeGroupVersion,
	)
	if err != nil {
		t.Fatalf("core.NewAPIGroupInfo().ParameterCodec.EncodeParameters() error = %v", err)
	}

	if got := values.Get("fieldSelector"); got != "status.phase=Active" {
		t.Errorf("core.NewAPIGroupInfo() fieldSelector = %q, want status.phase=Active", got)
	}
}

func TestGatewayAPIGroupInfo(t *testing.T) {
	scheme, err := newScheme()
	if err != nil {
		t.Fatalf("newScheme() error = %v, want nil", err)
	}

	mainREST := &testStorage{}
	statusREST := &testStorage{}
	storage := map[string]rest.Storage{
		"gateways":        mainREST,
		"gateways/status": statusREST,
	}

	codecs := serializer.NewCodecFactory(scheme)
	info := gatewayregistry.NewAPIGroupInfo(scheme, codecs, storage)
	mediaTypes := info.NegotiatedSerializer.SupportedMediaTypes()
	if _, ok := runtime.SerializerInfoForMediaType(mediaTypes, runtime.ContentTypeProtobuf); ok {
		t.Error("Gateway SupportedMediaTypes() contains Protobuf, want unsupported business encoding excluded")
	}

	for _, mediaType := range []string{runtime.ContentTypeJSON, runtime.ContentTypeYAML} {
		if _, ok := runtime.SerializerInfoForMediaType(mediaTypes, mediaType); !ok {
			t.Errorf("Gateway SupportedMediaTypes() lacks %q, want supported encoding retained", mediaType)
		}
	}

	coreMediaTypes := coreregistry.NewAPIGroupInfo(scheme, codecs, nil).NegotiatedSerializer.SupportedMediaTypes()
	if _, ok := runtime.SerializerInfoForMediaType(coreMediaTypes, runtime.ContentTypeProtobuf); !ok {
		t.Error("core SupportedMediaTypes() lacks Protobuf, want native encoding retained")
	}

	if info.Scheme != scheme {
		t.Errorf("gateway.NewAPIGroupInfo() scheme = %p, want %p", info.Scheme, scheme)
	}

	if len(info.PrioritizedVersions) != 1 || info.PrioritizedVersions[0] != v1alpha1.SchemeGroupVersion {
		t.Errorf("gateway.NewAPIGroupInfo() versions = %v, want [%s]",
			info.PrioritizedVersions, v1alpha1.SchemeGroupVersion)
	}

	gotStorage := info.VersionedResourcesStorageMap[v1alpha1.Version]
	if len(gotStorage) != len(storage) {
		t.Errorf("gateway.NewAPIGroupInfo() storage count = %d, want %d", len(gotStorage), len(storage))
	}

	if gotStorage["gateways"] != mainREST {
		t.Errorf("gateway.NewAPIGroupInfo() gateways storage = %T, want *testStorage", gotStorage["gateways"])
	}

	if gotStorage["gateways/status"] != statusREST {
		t.Errorf("gateway.NewAPIGroupInfo() gateways/status storage = %T, want *testStorage", gotStorage["gateways/status"])
	}

	values, err := info.ParameterCodec.EncodeParameters(
		&metav1.ListOptions{LabelSelector: "environment=production"},
		v1alpha1.SchemeGroupVersion,
	)
	if err != nil {
		t.Fatalf("gateway.NewAPIGroupInfo().ParameterCodec.EncodeParameters() error = %v, want nil", err)
	}

	if got := values.Get("labelSelector"); got != "environment=production" {
		t.Errorf("gateway.NewAPIGroupInfo().ParameterCodec.EncodeParameters() labelSelector = %q, want %q",
			got, "environment=production")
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
	internal := &coreapi.ConfigMap{}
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
	internal := &coreapi.ConfigMapList{}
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

func servingTestOptions(t *testing.T) (*Options, *net.TCPListener) {
	t.Helper()
	options, err := NewOptions()
	if err != nil {
		t.Fatalf("NewOptions() error = %v", err)
	}

	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatalf("ListenTCP(test serving) error = %v", err)
	}

	t.Cleanup(func() {
		if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("Close(test serving) error = %v", err)
		}
	})
	options.RecommendedOptions.SecureServing.Listener = listener
	options.RecommendedOptions.SecureServing.ServerCert.CertDirectory = ""
	// 只测试原生组装失败的清理，不创建 etcd 连接或依赖宿主 Kubernetes。
	options.RecommendedOptions.Etcd = nil
	options.RecommendedOptions.Authentication = nil
	options.RecommendedOptions.Authorization = nil
	options.RecommendedOptions.CoreAPI = nil
	options.RecommendedOptions.Admission = nil
	options.RecommendedOptions.Features.EnablePriorityAndFairness = false

	return options, listener
}

func (o unavailableRESTOptions) GetRESTOptions(schema.GroupResource, runtime.Object) (generic.RESTOptions, error) {
	return generic.RESTOptions{}, o.err
}

func (*testStorage) New() runtime.Object { return &gateway.Gateway{} }

func (*testStorage) Destroy() {}
