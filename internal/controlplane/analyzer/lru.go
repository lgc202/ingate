package analyzer

import (
	"container/list"
	"sync"
	"time"

	"github.com/lgc202/ingate/internal/pkg/gateway"
)

type apiAssetKey struct {
	cluster      string
	namespace    string
	host         string
	method       string
	pathTemplate string
}

type apiAssetEntry struct {
	key            apiAssetKey
	pendingSamples int64
	pendingErrors  int64
	suspectedLogin bool
	suggestedRule  string
	firstSeenAt    time.Time
	lastSeenAt     time.Time
}

type accountKey struct {
	cluster   string
	namespace string
	principal string
}

type accountEntry struct {
	key           accountKey
	pendingTotal  int64
	pendingErrors int64
	lastPath      string
	lastSeenAt    time.Time
}

// boundedAggregator 使用严格有界容量的 LRU 聚簇表追踪 API 资产和账号画像的增量批次。
// 面对高基数扫描流量时按 LRU 淘汰低频长尾路径，保证控制面内存恒定有界。
type boundedAggregator struct {
	mu           sync.Mutex
	maxPathSlots int
	maxAccounts  int

	assetOrder *list.List
	assetIndex map[apiAssetKey]*list.Element
	evicted    int64

	accountOrder *list.List
	accountIndex map[accountKey]*list.Element
}

func newBoundedAggregator(maxPathSlots, maxAccounts int) *boundedAggregator {
	if maxPathSlots <= 0 {
		maxPathSlots = defaultMaxPathSlots
	}

	if maxAccounts <= 0 {
		maxAccounts = defaultMaxPathSlots
	}

	return &boundedAggregator{
		maxPathSlots: maxPathSlots,
		maxAccounts:  maxAccounts,
		assetOrder:   list.New(),
		assetIndex:   make(map[apiAssetKey]*list.Element),
		accountOrder: list.New(),
		accountIndex: make(map[accountKey]*list.Element),
	}
}

func (g *boundedAggregator) Record(ev Event) {
	ts := ev.OccurredAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}

	cluster := gateway.NormalizeCluster(ev.Cluster)
	ns := ev.Namespace
	if ns == "" {
		ns = "default"
	}

	host := ev.Host
	if host == "" {
		host = "unknown"
	}

	method := ev.Method
	if method == "" {
		method = "GET"
	}

	pathTpl := NormalizePath(ev.Path)
	isErr := ev.StatusCode >= 400

	g.mu.Lock()
	defer g.mu.Unlock()

	g.recordAssetLocked(apiAssetKey{
		cluster:      cluster,
		namespace:    ns,
		host:         host,
		method:       method,
		pathTemplate: pathTpl,
	}, isErr, ts)

	if ev.Principal != "" {
		g.recordAccountLocked(accountKey{
			cluster:   cluster,
			namespace: ns,
			principal: ev.Principal,
		}, isErr, pathTpl, ts)
	}
}

func (g *boundedAggregator) DrainDeltas() ([]APIAsset, []AccountProfile) {
	g.mu.Lock()
	defer g.mu.Unlock()

	var assets []APIAsset
	for elem := g.assetOrder.Front(); elem != nil; elem = elem.Next() {
		entry := elem.Value.(*apiAssetEntry)
		if entry.pendingSamples == 0 {
			continue
		}

		assets = append(assets, APIAsset{
			Cluster:        entry.key.cluster,
			Namespace:      entry.key.namespace,
			Host:           entry.key.host,
			Method:         entry.key.method,
			PathTemplate:   entry.key.pathTemplate,
			SampleCount:    entry.pendingSamples,
			ErrorCount:     entry.pendingErrors,
			SuspectedLogin: entry.suspectedLogin,
			SuggestedRule:  entry.suggestedRule,
			FirstSeenAt:    entry.firstSeenAt,
			LastSeenAt:     entry.lastSeenAt,
		})
		entry.pendingSamples = 0
		entry.pendingErrors = 0
	}

	var profiles []AccountProfile
	for elem := g.accountOrder.Front(); elem != nil; elem = elem.Next() {
		entry := elem.Value.(*accountEntry)
		if entry.pendingTotal == 0 {
			continue
		}

		profiles = append(profiles, AccountProfile{
			Cluster:       entry.key.cluster,
			Namespace:     entry.key.namespace,
			Principal:     entry.key.principal,
			TotalRequests: entry.pendingTotal,
			ErrorRequests: entry.pendingErrors,
			LastPath:      entry.lastPath,
			LastSeenAt:    entry.lastSeenAt,
		})
		entry.pendingTotal = 0
		entry.pendingErrors = 0
	}

	return assets, profiles
}

func (g *boundedAggregator) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()

	var suspected int
	for elem := g.assetOrder.Front(); elem != nil; elem = elem.Next() {
		if elem.Value.(*apiAssetEntry).suspectedLogin {
			suspected++
		}
	}

	return Stats{
		ActivePathSlots:    len(g.assetIndex),
		ActiveAccountSlots: len(g.accountIndex),
		EvictedPaths:       g.evicted,
		SuspectedLogins:    suspected,
	}
}

func (g *boundedAggregator) recordAssetLocked(key apiAssetKey, isErr bool, ts time.Time) {
	if elem, ok := g.assetIndex[key]; ok {
		entry := elem.Value.(*apiAssetEntry)
		entry.pendingSamples++
		if isErr {
			entry.pendingErrors++
		}

		if ts.After(entry.lastSeenAt) {
			entry.lastSeenAt = ts
		}

		g.assetOrder.MoveToFront(elem)

		return
	}

	if len(g.assetIndex) >= g.maxPathSlots {
		if tail := g.assetOrder.Back(); tail != nil {
			old := tail.Value.(*apiAssetEntry)
			delete(g.assetIndex, old.key)
			g.assetOrder.Remove(tail)
			g.evicted++
		}
	}

	suspected, suggestedRule := DetectSuspectedLogin(key.host, key.method, key.pathTemplate)
	entry := &apiAssetEntry{
		key:            key,
		pendingSamples: 1,
		suspectedLogin: suspected,
		suggestedRule:  suggestedRule,
		firstSeenAt:    ts,
		lastSeenAt:     ts,
	}
	if isErr {
		entry.pendingErrors = 1
	}

	g.assetIndex[key] = g.assetOrder.PushFront(entry)
}

func (g *boundedAggregator) recordAccountLocked(key accountKey, isErr bool, pathTpl string, ts time.Time) {
	if elem, ok := g.accountIndex[key]; ok {
		entry := elem.Value.(*accountEntry)
		entry.pendingTotal++
		if isErr {
			entry.pendingErrors++
		}

		entry.lastPath = pathTpl
		if ts.After(entry.lastSeenAt) {
			entry.lastSeenAt = ts
		}

		g.accountOrder.MoveToFront(elem)

		return
	}

	if len(g.accountIndex) >= g.maxAccounts {
		if tail := g.accountOrder.Back(); tail != nil {
			old := tail.Value.(*accountEntry)
			delete(g.accountIndex, old.key)
			g.accountOrder.Remove(tail)
		}
	}

	entry := &accountEntry{
		key:          key,
		pendingTotal: 1,
		lastPath:     pathTpl,
		lastSeenAt:   ts,
	}
	if isErr {
		entry.pendingErrors = 1
	}

	g.accountIndex[key] = g.accountOrder.PushFront(entry)
}
