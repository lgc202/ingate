package xds

import (
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
)

// aiResourceCache 将独立的 AI IR 键编译到 LinearCache。
type aiResourceCache struct {
	cache       *cachev3.LinearCache
	initialized atomic.Bool
	resources   dataplane.IRMap[string, dataplane.AIResource]
	// pending 只在原生缓存已安装但通知失败时保留，访问由 IRMap 串行化。
	pending map[string]types.Resource
}

func newAIResourceCache() *aiResourceCache {
	return &aiResourceCache{cache: cachev3.NewLinearCache(aidataplanev1.ResourceType)}
}

func (c *aiResourceCache) apply(
	resources map[string]dataplane.AIResource,
	scope func(string) bool,
	initialize bool,
) error {
	return c.resources.Apply(func(desired map[string]dataplane.AIResource) error {
		for name := range desired {
			if scope == nil || scope(name) {
				delete(desired, name)
			}
		}

		for name, resource := range resources {
			desired[name] = resource
		}

		return nil
	}, func(changes []dataplane.IRUpdate[string, dataplane.AIResource]) (bool, error) {
		return c.install(changes, initialize)
	})
}

func (c *aiResourceCache) install(
	changes []dataplane.IRUpdate[string, dataplane.AIResource],
	initialize bool,
) (bool, error) {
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

		resource, err := change.Value.Compile(change.Key)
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

func consumerKeyResource(name string) bool {
	return strings.HasPrefix(name, "consumer-key/") || strings.HasPrefix(name, "consumer-rate-limit/")
}
