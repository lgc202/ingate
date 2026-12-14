package apiserver

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	utilerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/apiserver/pkg/admission"
	apiopenapi "k8s.io/apiserver/pkg/endpoints/openapi"
	genericapiserver "k8s.io/apiserver/pkg/server"
	genericoptions "k8s.io/apiserver/pkg/server/options"
	serverstorage "k8s.io/apiserver/pkg/server/storage"
	"k8s.io/apiserver/pkg/util/compatibility"

	"github.com/lgc202/ingate/internal/pkg/version"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	generatedopenapi "github.com/lgc202/ingate/pkg/generated/openapi"
)

const (
	componentName         = "ingate-apiserver"
	defaultEtcdPathPrefix = "/registry"
	openAPITitle          = "Ingate API Server"
)

// Options 保存 API Server 的启动选项及其序列化依赖。
type Options struct {
	RecommendedOptions *genericoptions.RecommendedOptions

	scheme *runtime.Scheme
	codecs serializer.CodecFactory
}

// Config 保存尚可由启动选项修改的 Generic API Server 配置。
type Config struct {
	GenericConfig *genericapiserver.RecommendedConfig
	Scheme        *runtime.Scheme
	codecs        serializer.CodecFactory

	// 保存本地 Informer 工厂，将退出清理责任随配置移交给 Server.New；Admission 关闭时为 nil。
	namespaceInitializer *namespaceLifecycleInitializer
}

type completedConfig struct {
	genericConfig        genericapiserver.CompletedConfig
	scheme               *runtime.Scheme
	codecs               serializer.CodecFactory
	namespaceInitializer *namespaceLifecycleInitializer
}

// CompletedConfig 保存已经完成默认值计算的配置。
// 私有指针防止包外绕过 Config.Complete 构造有效值。
type CompletedConfig struct {
	*completedConfig
}

// NewCommand 创建 API Server 的启动命令。
func NewCommand(ctx context.Context, options *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:     componentName,
		Short:   "Run the Ingate API server",
		Version: version.Get().Text(),
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// 校验先于 Config：后者可能准备 HTTPS Listener。
			if err := options.Validate(); err != nil {
				return err
			}

			return options.Run(cmd.Context())
		},
	}
	cmd.SetContext(ctx)
	cmd.SetVersionTemplate("{{.Version}}\n")
	options.AddFlags(cmd.Flags())

	return cmd
}

// NewOptions 创建具有标准默认值的 API Server 启动选项。
func NewOptions() (*Options, error) {
	scheme, err := newScheme()
	if err != nil {
		return nil, fmt.Errorf("create API scheme: %w", err)
	}

	codecs := serializer.NewCodecFactory(scheme)
	recommendedOptions := genericoptions.NewRecommendedOptions(
		defaultEtcdPathPrefix,
		codecs.LegacyCodec(corev1.SchemeGroupVersion, gatewayv1alpha1.SchemeGroupVersion),
	)
	// Ingate API Server 独立运行，不依赖宿主集群 ConfigMap、APF 或外部 Webhook/Policy 准入。
	recommendedOptions.Authentication.SkipInClusterLookup = true
	recommendedOptions.Features.EnablePriorityAndFairness = false
	recommendedOptions.Admission.DisablePlugins = append(
		recommendedOptions.Admission.DisablePlugins,
		"MutatingAdmissionPolicy",
		"MutatingAdmissionWebhook",
		"ValidatingAdmissionPolicy",
		"ValidatingAdmissionWebhook",
	)

	return &Options{
		RecommendedOptions: recommendedOptions,
		scheme:             scheme,
		codecs:             codecs,
	}, nil
}

// AddFlags 注册 Generic API Server 的标准启动参数。
func (o *Options) AddFlags(fs *pflag.FlagSet) {
	o.RecommendedOptions.AddFlags(fs)
}

// Validate 校验 API Server 的启动选项。
func (o *Options) Validate() error {
	return utilerrors.NewAggregate(o.RecommendedOptions.Validate())
}

// Run 组装并运行 API Server，直到 ctx 取消或服务返回错误。
func (o *Options) Run(ctx context.Context) error {
	config, err := o.Config()
	if err != nil {
		return err
	}

	server, err := config.Complete().New()
	if err != nil {
		return err
	}

	// Generic API Server 统一管理启动与优雅退出。
	return server.GenericAPIServer.PrepareRun().RunWithContext(ctx)
}

// Config 将已校验的选项应用到尚可修改的 Server 配置。
func (o *Options) Config() (*Config, error) {
	// 未配置证书时由上游生成 localhost/127.0.0.1 自签名证书；监听地址仍由启动选项决定。
	if err := o.RecommendedOptions.SecureServing.MaybeDefaultWithSelfSignedCerts(
		"localhost",
		nil,
		[]net.IP{net.ParseIP("127.0.0.1")},
	); err != nil {
		return nil, fmt.Errorf("default serving certificate: %w", err)
	}

	genericConfig := genericapiserver.NewRecommendedConfig(o.codecs)
	genericConfig.EffectiveVersion = compatibility.DefaultBuildEffectiveVersion()
	genericConfig.FeatureGate = o.RecommendedOptions.FeatureGate

	definitionNamer := apiopenapi.NewDefinitionNamer(o.scheme)
	genericConfig.OpenAPIConfig = genericapiserver.DefaultOpenAPIConfig(
		generatedopenapi.GetOpenAPIDefinitions,
		definitionNamer,
	)
	genericConfig.OpenAPIConfig.Info.Title = openAPITitle
	genericConfig.OpenAPIV3Config = genericapiserver.DefaultOpenAPIV3Config(
		generatedopenapi.GetOpenAPIDefinitions,
		definitionNamer,
	)
	genericConfig.OpenAPIV3Config.Info.Title = openAPITitle

	// ApplyTo 准备存储、认证和 HTTPS Listener，但不启动请求处理循环。
	namespaceInitializer, err := o.applyRecommendedOptions(genericConfig)
	if err != nil {
		// ApplyTo 可能在后续初始化失败前已准备 HTTPS；此时还没有 Server 接管。
		return nil, errors.Join(
			fmt.Errorf("apply recommended API server options: %w", err),
			closeSecureServing(genericConfig.SecureServing),
		)
	}

	return &Config{
		GenericConfig:        genericConfig,
		Scheme:               o.scheme,
		codecs:               o.codecs,
		namespaceInitializer: namespaceInitializer,
	}, nil
}

// Complete 完成 Generic API Server 配置的默认值计算。
// 它会修改 Config.GenericConfig，应在应用全部启动选项后调用。
func (c *Config) Complete() CompletedConfig {
	completed := &completedConfig{
		genericConfig:        c.GenericConfig.Complete(),
		scheme:               c.Scheme,
		codecs:               c.codecs,
		namespaceInitializer: c.namespaceInitializer,
	}

	return CompletedConfig{completedConfig: completed}
}

// applyRecommendedOptions 保留官方配置链，只接入按资源编码的存储和本地 Namespace 准入依赖。
// 返回的初始化器持有尚未启动的工厂，由 Config 传递给 Server.New 接管退出清理。
func (o *Options) applyRecommendedOptions(
	config *genericapiserver.RecommendedConfig,
) (*namespaceLifecycleInitializer, error) {
	if options := o.RecommendedOptions.Etcd; options != nil {
		factory, err := newStorageFactory(options, o.scheme, o.codecs, config)
		if err != nil {
			return nil, err
		}

		if err := options.ApplyWithStorageFactoryTo(factory, &config.Config); err != nil {
			return nil, fmt.Errorf("apply resource storage options: %w", err)
		}
	}

	// Etcd 已应用；浅副本仅跳过这一次重复调用，额外初始化器也只在副本上替换，
	// 不修改调用方持有的原始启动选项。
	recommended := *o.RecommendedOptions
	recommended.Etcd = nil
	var namespaceInitializer *namespaceLifecycleInitializer
	if recommended.Admission != nil {
		extraInitializers := recommended.ExtraAdmissionInitializers
		// 不能在 ApplyTo 前创建本地客户端：框架须先准备 HTTPS 和 LoopbackClientConfig。
		// ExtraAdmissionInitializers 是官方的后置扩展入口，宿主 CoreAPI 此时也已准备好。
		recommended.ExtraAdmissionInitializers = func(
			config *genericapiserver.RecommendedConfig,
		) ([]admission.PluginInitializer, error) {
			initializers, err := extraInitializers(config)
			if err != nil {
				return nil, err
			}

			namespaceInitializer, err = newNamespaceLifecycleInitializer(config)
			if err != nil {
				return nil, err
			}

			// 框架先向插件注入宿主依赖，再依次执行额外初始化器；放在最后才能让
			// NamespaceLifecycle 最终使用本地依赖，而不改变其它插件和原扩展的接线。
			return append(initializers, namespaceInitializer), nil
		}
	}

	if err := recommended.ApplyTo(config); err != nil {
		// 后续框架装配失败时，没有 Server 接管工厂；此时 Hook 尚未执行，可以直接关闭。
		if namespaceInitializer != nil {
			namespaceInitializer.informers.Shutdown()
		}

		return nil, err
	}

	return namespaceInitializer, nil
}

func newStorageFactory(
	options *genericoptions.EtcdOptions,
	scheme *runtime.Scheme,
	codecs serializer.CodecFactory,
	config *genericapiserver.RecommendedConfig,
) (*serverstorage.DefaultStorageFactory, error) {
	storageConfig := options.StorageConfig
	if storageConfig.StorageObjectCountTracker == nil {
		storageConfig.StorageObjectCountTracker = config.StorageObjectCountTracker
	}

	encoding := serverstorage.NewDefaultResourceEncodingConfigForEffectiveVersion(scheme, config.EffectiveVersion)
	resources := serverstorage.NewResourceConfig()
	resources.EnableVersions(gatewayv1alpha1.SchemeGroupVersion)
	resources.EnableResources(
		corev1.SchemeGroupVersion.WithResource("namespaces"),
		corev1.SchemeGroupVersion.WithResource("configmaps"),
		corev1.SchemeGroupVersion.WithResource("secrets"),
	)

	factory := serverstorage.NewDefaultStorageFactory(
		storageConfig,
		options.DefaultStorageMediaType,
		codecs,
		encoding,
		resources,
		nil,
	)

	overrides, err := genericoptions.ParseEtcdServersOverrides(options.EtcdServersOverrides)
	if err != nil {
		return nil, fmt.Errorf("parse resource storage servers: %w", err)
	}

	for _, override := range overrides {
		factory.SetEtcdLocation(override.GroupResource, override.Servers)
	}

	return factory, nil
}

// closeSecureServing 回收配置阶段已取得的 Listener，或容忍原生 HTTP Server 已经关闭它。
// Secure Serving 可由上游选项禁用；本函数不创建监听器，也不管理运行循环。
func closeSecureServing(serving *genericapiserver.SecureServingInfo) error {
	if serving == nil || serving.Listener == nil {
		return nil
	}

	if err := serving.Listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		return fmt.Errorf("close HTTPS listener: %w", err)
	}

	return nil
}
