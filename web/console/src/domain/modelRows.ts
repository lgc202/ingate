import {
  extractRouteModels,
  type AIBackendRef,
  type ModelRoute,
  type ModelRule,
} from './resources';

export const maxModelBackendRefs = 8;

export interface ModelRowTarget {
  // 目标模型服务的稳定标识。
  backendName: string;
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

export function defaultModelTarget(backendName = '', priority = 0): ModelRowTarget {
  return {
    backendName,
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

// 将底层 ModelRouteRule 展开为扁平的「对外模型名 → 上游目标列表」行，便于表格编辑。
export function rulesToModelRows(rules: ModelRule[]): FlatModelRow[] {
  const rows: FlatModelRow[] = [];
  for (const rule of rules) {
    const refs = rule.backendRefs?.length ? rule.backendRefs : [{ name: '' }];
    const buildTargets = (clientModel: string, wildcard: boolean): ModelRowTarget[] =>
      refs.map((ref) => ({
        backendName: ref.name ?? '',
        upstreamModel: wildcard
          ? (ref.modelNameOverride ?? '')
          : ref.modelNameOverride || clientModel,
        weight: ref.weight ?? 1,
        priority: ref.priority ?? 0,
      }));

    if (!rule.matches?.length) {
      rows.push({
        clientModel: '*',
        targets: buildTargets('*', true),
      });
      continue;
    }

    for (const match of rule.matches) {
      if (!match.headers?.length) {
        rows.push({
          clientModel: '*',
          targets: buildTargets('*', true),
        });
        continue;
      }

      const clientModel = match.headers[0]?.value ?? '';
      rows.push({
        clientModel,
        targets: buildTargets(clientModel, false),
      });
    }
  }

  return rows.length > 0 ? rows : [{ clientModel: '', targets: [defaultModelTarget()] }];
}

// 将扁平表格行还原为符合后端契约的 ModelRouteRule（单目标同名透传自动合并，多目标独立保留权重与优先级）。
export function modelRowsToRules(rows: FlatModelRow[]): ModelRule[] {
  const rules: ModelRule[] = [];
  const passthroughIndex = new Map<string, number>();

  for (const row of rows) {
    const client = row.clientModel;
    const isWildcard = client.trim() === '*';
    const rawTargets = row.targets.length > 0 ? row.targets : [defaultModelTarget()];
    const backendRefs: AIBackendRef[] = rawTargets.map((target) => {
      const override =
        !isWildcard && (!target.upstreamModel || target.upstreamModel === client)
          ? ''
          : target.upstreamModel;
      const weight = Math.max(1, Math.min(1000, Math.trunc(target.weight || 1)));
      const priority = Math.max(0, Math.min(10, Math.trunc(target.priority || 0)));
      const ref: AIBackendRef = {
        name: target.backendName,
        modelNameOverride: override,
      };
      if (rawTargets.length > 1 || weight !== 1) {
        ref.weight = weight;
      }
      if (rawTargets.length > 1 || priority !== 0) {
        ref.priority = priority;
      }
      return ref;
    });

    if (isWildcard) {
      rules.push({ matches: [], backendRefs });
      continue;
    }

    const match = {
      headers: [{ name: 'x-ai-eg-model', type: 'Exact', value: client }],
    };

    // 单目标、同名透传且默认权重/优先级时，合并到同一条规则中（单服务可容纳至多 128 个模型）。
    const single = backendRefs.length === 1 ? backendRefs[0] : undefined;
    if (
      single &&
      !single.modelNameOverride &&
      single.name &&
      client !== '' &&
      (single.weight ?? 1) === 1 &&
      (single.priority ?? 0) === 0
    ) {
      const existingIndex = passthroughIndex.get(single.name);
      if (existingIndex !== undefined && (rules[existingIndex].matches?.length ?? 0) < 128) {
        rules[existingIndex].matches!.push(match);
        continue;
      }

      passthroughIndex.set(single.name, rules.length);
    }

    rules.push({
      matches: [match],
      backendRefs,
    });
  }

  return rules;
}

export function findModelRouteConflicts(
  draft: Pick<ModelRoute, 'namespace' | 'rules' | 'parentRefs'> & { name?: string },
  routes: ModelRoute[],
) {
  const models = new Set(extractRouteModels(draft));
  const parents = (draft.parentRefs ?? []).filter((parent) => parent.name);
  if (!parents.length || !models.size) return [];

  return routes.flatMap((route) => {
    if (route.name === draft.name || route.namespace !== draft.namespace) return [];
    // 省略监听名表示附着到网关的全部合格入口。
    const overlaps = parents.some((parent) =>
      route.parentRefs?.some(
        (other) =>
          parent.name === other.name &&
          (!parent.sectionName || !other.sectionName || parent.sectionName === other.sectionName),
      ),
    );
    if (!overlaps) return [];

    const shared = extractRouteModels(route).filter((model) => models.has(model));
    return shared.length ? [{ route, models: shared }] : [];
  });
}
