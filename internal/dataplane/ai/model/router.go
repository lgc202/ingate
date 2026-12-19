package model

import (
	"cmp"
	"slices"
	"time"

	"github.com/lgc202/ingate/internal/dataplane/snapshot"
)

// orderCandidates 按优先级升序与同层加权随机排列候选上游，返回尝试顺序及规则最高优先级。
// 健康候选优先于冷却中的候选；当全部候选都处于冷却期时，仍按优先级保底放行避免全盘拒绝。
func orderCandidates(
	targets []snapshot.ModelBackend,
	requestedModel string,
	cooldown *cooldownTracker,
	now time.Time,
	randInt func(int) int,
) ([]snapshot.ModelBackend, uint32) {
	if len(targets) == 0 {
		return nil, 0
	}

	if len(targets) == 1 {
		return targets, targets[0].Priority
	}

	// 1. 按优先级升序复制并找出最高优先级（数字最小）。
	sorted := slices.Clone(targets)
	slices.SortStableFunc(sorted, func(a, b snapshot.ModelBackend) int {
		return cmp.Compare(a.Priority, b.Priority)
	})
	minPriority := sorted[0].Priority

	// 2. 逐优先级层拆分健康与冷却候选，每组内部按权重无放回随机排列。
	healthy := make([]snapshot.ModelBackend, 0, len(sorted))
	cooling := make([]snapshot.ModelBackend, 0, len(sorted))

	for start := 0; start < len(sorted); {
		priority := sorted[start].Priority
		end := start + 1
		for end < len(sorted) && sorted[end].Priority == priority {
			end++
		}

		var tierHealthy, tierCooling []snapshot.ModelBackend
		for _, target := range sorted[start:end] {
			key := cooldownKeyFor(target, requestedModel)
			if cooldown.isCooling(key, now) {
				tierCooling = append(tierCooling, target)
			} else {
				tierHealthy = append(tierHealthy, target)
			}
		}

		healthy = append(healthy, weightedShuffle(tierHealthy, randInt)...)
		cooling = append(cooling, weightedShuffle(tierCooling, randInt)...)
		start = end
	}

	return append(healthy, cooling...), minPriority
}

func cooldownKeyFor(target snapshot.ModelBackend, requestedModel string) cooldownKey {
	return cooldownKey{
		targetName:    target.TargetName,
		upstreamModel: cmp.Or(target.ModelNameOverride, requestedModel),
	}
}

func weightedShuffle(targets []snapshot.ModelBackend, randInt func(int) int) []snapshot.ModelBackend {
	if len(targets) <= 1 {
		return targets
	}

	remaining := slices.Clone(targets)
	result := make([]snapshot.ModelBackend, 0, len(remaining))
	for len(remaining) > 0 {
		if len(remaining) == 1 {
			result = append(result, remaining[0])
			break
		}

		total := 0
		for _, target := range remaining {
			total += effectiveWeight(target.Weight)
		}

		pick := randInt(total)
		chosen := len(remaining) - 1
		acc := 0
		for i, target := range remaining {
			acc += effectiveWeight(target.Weight)
			if pick < acc {
				chosen = i
				break
			}
		}

		result = append(result, remaining[chosen])
		remaining = slices.Delete(remaining, chosen, chosen+1)
	}

	return result
}

func effectiveWeight(weight uint32) int {
	if weight == 0 {
		return 1
	}

	return int(weight)
}
