package xds

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	"google.golang.org/protobuf/proto"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane/ir"
)

// aiResourceCache 将独立的 AI IR 键编译到 LinearCache。
type aiResourceCache struct {
	cache       *cachev3.LinearCache
	initialized atomic.Bool
	resources   ir.Map[string, aiResourceIR]
	// pending 只在原生缓存已安装但通知失败时保留，访问由 IR Map 串行化。
	pending map[string]types.Resource
}

type aiResourceIR struct {
	resource dataplane.AIResource
}

type protoResource struct {
	message *aidataplanev1.Resource
}

func newAIResourceCache() *aiResourceCache {
	return &aiResourceCache{cache: cachev3.NewLinearCache(aidataplanev1.ResourceType)}
}

// Equal 把相等性判断交给资源自己的编译输入。
func (r aiResourceIR) Equal(other aiResourceIR) bool {
	return r.resource.Equal(other.resource)
}

func (c *aiResourceCache) publish(ctx context.Context, resources []*aidataplanev1.Resource) error {
	desired := make(map[string]dataplane.AIResource, len(resources))
	for _, resource := range resources {
		name := resource.GetName()
		if _, exists := desired[name]; exists {
			return fmt.Errorf("duplicate AI Proxy resource %q", name)
		}

		desired[name] = protoResource{message: proto.CloneOf(resource)}
	}

	return c.apply(ctx, desired, nil, true)
}

func (c *aiResourceCache) apply(
	_ context.Context,
	resources map[string]dataplane.AIResource,
	scope func(string) bool,
	initialize bool,
) error {
	return c.resources.Apply(func(desired map[string]aiResourceIR) error {
		for name := range desired {
			if scope == nil || scope(name) {
				delete(desired, name)
			}
		}

		for name, resource := range resources {
			desired[name] = aiResourceIR{resource: resource}
		}

		return nil
	}, func(changes []ir.Update[string, aiResourceIR]) (bool, error) {
		return c.install(changes, initialize)
	})
}

func (c *aiResourceCache) install(changes []ir.Update[string, aiResourceIR], initialize bool) (bool, error) {
	if len(changes) == 0 && len(c.pending) == 0 && (!initialize || c.initialized.Load()) {
		return true, nil
	}

	updates := make(map[string]types.Resource)
	var removals []string
	for _, change := range changes {
		if change.Delete {
			updates[change.Key] = nil
			continue
		}

		resource, err := change.Value.resource.Compile(change.Key)
		if err != nil {
			return false, err
		}

		updates[change.Key] = resource
	}

	for name, resource := range c.pending {
		if _, found := updates[name]; !found {
			updates[name] = resource
		}
	}

	for name, resource := range updates {
		if resource == nil {
			removals = append(removals, name)
			delete(updates, name)
		}
	}

	err := c.cache.UpdateResources(updates, removals)
	if initialize {
		c.initialized.Store(true)
	}

	c.pending = nil
	if err != nil {
		c.pending = updates
		for _, name := range removals {
			c.pending[name] = nil
		}

		return true, fmt.Errorf("notify AI Proxy resource watches: %w", err)
	}

	return true, nil
}

// Equal 比较直接发布的 protobuf 消息。
func (r protoResource) Equal(other dataplane.AIResource) bool {
	value, ok := other.(protoResource)

	return ok && proto.Equal(r.message, value.message)
}

// Compile 返回归发布端所有的 protobuf。
func (r protoResource) Compile(_ string) (*aidataplanev1.Resource, error) {
	return r.message, nil
}

func consumerKeyResource(name string) bool {
	return strings.HasPrefix(name, "consumer-key/")
}
