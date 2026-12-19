import { extractRouteModels, type ModelRoute, type ModelRule, type ModelTarget } from './resources';

export const maxModelTargets = 8;

export interface ModelRowTarget {
  // 目标模型服务的稳定标识。
  backend: string;
  // 发往上游的实际模型名；留空或与 clientModel 相同表示原样透传。
  upstreamModel: string;
  // 同优先级内的相对分流权重（1..1000）。
  weight: number;
  // 故障降级优先级（0..10，数字越小越优先）。
  priority: number;
}

export interface FlatModelRow {
  // 对外模型名；填 "*" 表示匹配任意模型（catch-all）。
  clientModel: string;
  // 1..8 个上游候选目标。
  targets: ModelRowTarget[];
}

export function defaultModelTarget(backend = '', priority = 0): ModelRowTarget {
  return {
    backend,
    upstreamModel: '',
    weight: 1,
    priority,
  };
}

export function formatPriorityLabel(priority: number): string {
  return priority === 0 ? '主 (P0)' : `备 ${priority} (P${priority})`;
}

// 计算同优先级内各目标的分流百分比；仅当该优先级包含至少 2 个目标时返回百分比。
export function tierWeightPercent(
  targets: ReadonlyArray<{ weight?: number; priority?: number }>,
  index: number,
): number | undefined {
  const current = targets[index];
  if (!current) return undefined;
  const priority = current.priority ?? 0;
  let sameTierCount = 0;
  let totalWeight = 0;
  for (const item of targets) {
    if ((item.priority ?? 0) === priority) {
      sameTierCount++;
      totalWeight += Math.max(1, item.weight ?? 1);
    }
  }

  if (sameTierCount <= 1 || totalWeight <= 0) return undefined;
  return Math.round((Math.max(1, current.weight ?? 1) / totalWeight) * 100);
}

// 将 V2 一等 ModelRouteRule 展开为扁平的「对外模型名 → 上游目标列表」行。
export function rulesToModelRows(rules: ModelRule[]): FlatModelRow[] {
  const rows: FlatModelRow[] = [];
  for (const rule of rules) {
    const rawTargets = rule.targets?.length ? rule.targets : [{ backend: '' }];
    const buildTargets = (clientModel: string, wildcard: boolean): ModelRowTarget[] =>
      rawTargets.map((target) => ({
        backend: target.backend ?? '',
        upstreamModel: wildcard
          ? (target.modelOverride ?? '')
          : target.modelOverride || clientModel,
        weight: target.weight ?? 1,
        priority: target.priority ?? 0,
      }));

    if (!rule.models?.length) {
      rows.push({
        clientModel: '*',
        targets: buildTargets('*', true),
      });
      continue;
    }

    for (const model of rule.models) {
      const wildcard = model.trim() === '*';
      rows.push({
        clientModel: wildcard ? '*' : model,
        targets: buildTargets(model, wildcard),
      });
    }
  }

  return rows.length > 0 ? rows : [{ clientModel: '', targets: [defaultModelTarget()] }];
}

// 将扁平表格行还原为符合 V2 契约的 ModelRouteRule（单目标同名透传自动合并，多目标保留权重与优先级）。
export function modelRowsToRules(rows: FlatModelRow[]): ModelRule[] {
  const rules: ModelRule[] = [];
  const passthroughIndex = new Map<string, number>();

  for (const row of rows) {
    const client = row.clientModel;
    const isWildcard = client.trim() === '*';
    const rawTargets = row.targets.length > 0 ? row.targets : [defaultModelTarget()];
    const targets: ModelTarget[] = rawTargets.map((target) => {
      const override =
        !isWildcard && (!target.upstreamModel || target.upstreamModel === client)
          ? ''
          : target.upstreamModel;
      const weight = Math.max(1, Math.min(1000, Math.trunc(target.weight || 1)));
      const priority = Math.max(0, Math.min(10, Math.trunc(target.priority || 0)));
      const out: ModelTarget = {
        backend: target.backend,
        weight,
        priority,
      };
      if (override) {
        out.modelOverride = override;
      }
      return out;
    });

    if (isWildcard) {
      rules.push({ models: ['*'], targets });
      continue;
    }

    const single = targets.length === 1 ? targets[0] : undefined;
    if (
      single &&
      !single.modelOverride &&
      single.backend &&
      client !== '' &&
      (single.weight ?? 1) === 1 &&
      (single.priority ?? 0) === 0
    ) {
      const existingIndex = passthroughIndex.get(single.backend);
      if (existingIndex !== undefined && (rules[existingIndex].models?.length ?? 0) < 128) {
        rules[existingIndex].models!.push(client);
        continue;
      }

      passthroughIndex.set(single.backend, rules.length);
    }

    rules.push({
      models: [client],
      targets,
    });
  }

  return rules;
}

export function findModelRouteConflicts(
  draft: Pick<ModelRoute, 'namespace' | 'rules' | 'gatewayRefs'> & { name?: string },
  routes: ModelRoute[],
) {
  const models = new Set(extractRouteModels(draft));
  const refs = (draft.gatewayRefs ?? []).filter((ref) => ref.gateway);
  if (!refs.length || !models.size) return [];

  return routes.flatMap((route) => {
    if (route.name === draft.name || route.namespace !== draft.namespace) return [];
    const overlaps = refs.some((ref) =>
      route.gatewayRefs?.some(
        (other) =>
          ref.gateway === other.gateway &&
          (!ref.listener || !other.listener || ref.listener === other.listener),
      ),
    );
    if (!overlaps) return [];

    const shared = extractRouteModels(route).filter((model) => models.has(model));
    return shared.length ? [{ route, models: shared }] : [];
  });
}
