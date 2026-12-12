package dataplane

import (
	"maps"
	"reflect"
	"sync"
)

// IRUpdate 表示单个命名 IR 键的新增、修改或删除。
type IRUpdate[K comparable, V any] struct {
	Key    K
	Value  V
	Delete bool
}

// IRMap 串行计算不可变 IR 的键值差异，仅在发布安装成功后提交新状态。
type IRMap[K comparable, V any] struct {
	mu     sync.Mutex
	values map[K]V
}

type equaler[V any] interface {
	Equal(V) bool
}

// Apply 复制当前 IR 供 edit 编辑，仅将发生变化的键交给 publish。
// publish 返回 applied=false 时保留上一份已提交 IR。
func (m *IRMap[K, V]) Apply(
	edit func(map[K]V) error,
	publish func([]IRUpdate[K, V]) (bool, error),
) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	desired := make(map[K]V, len(m.values))
	maps.Copy(desired, m.values)
	if err := edit(desired); err != nil {
		return err
	}

	changes := diffIR(m.values, desired)
	applied, err := publish(changes)
	if applied {
		m.values = desired
	}

	return err
}

func diffIR[K comparable, V any](current, desired map[K]V) []IRUpdate[K, V] {
	var updates []IRUpdate[K, V]
	for key, value := range desired {
		previous, found := current[key]
		if !found || !equalIRValues(previous, value) {
			updates = append(updates, IRUpdate[K, V]{Key: key, Value: value})
		}
	}

	for key, previous := range current {
		if _, found := desired[key]; !found {
			updates = append(updates, IRUpdate[K, V]{Key: key, Value: previous, Delete: true})
		}
	}

	return updates
}

func equalIRValues[V any](a, b V) bool {
	if eq, ok := any(a).(equaler[V]); ok {
		return eq.Equal(b)
	}

	return reflect.DeepEqual(a, b)
}
