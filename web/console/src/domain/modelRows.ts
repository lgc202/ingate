import { extractRouteModels, type ModelRoute, type ModelRule } from './resources';

export interface FlatModelRow {
  // 对外模型名；填 "*" 表示匹配任意模型（catch-all）。
  clientModel: string;
  // 目标模型服务的稳定标识。
  backendName: string;
  // 发往上游的实际模型名；留空或与 clientModel 相同表示原样透传。
  upstreamModel: string;
}

// 将底层 ModelRouteRule 展开为扁平的「对外模型名 → 模型服务 / 上游模型」行，便于表格编辑。
export function rulesToModelRows(rules: ModelRule[]): FlatModelRow[] {
  const rows: FlatModelRow[] = [];
  for (const rule of rules) {
    const backendName = rule.backendRefs?.[0]?.name ?? '';
    const override = rule.backendRefs?.[0]?.modelNameOverride ?? '';
    if (!rule.matches?.length) {
      rows.push({
        clientModel: '*',
        backendName,
        upstreamModel: override,
      });
      continue;
    }

    for (const match of rule.matches) {
      if (!match.headers?.length) {
        rows.push({
          clientModel: '*',
          backendName,
          upstreamModel: override,
        });
        continue;
      }

      const clientModel = match.headers[0]?.value ?? '';
      rows.push({
        clientModel,
        backendName,
        upstreamModel: override || clientModel,
      });
    }
  }

  return rows.length > 0 ? rows : [{ clientModel: '', backendName: '', upstreamModel: '' }];
}

// 将扁平表格行还原为符合后端契约的 ModelRouteRule（自动合并同服务同透传目标，避免触碰规则条数上限）。
export function modelRowsToRules(rows: FlatModelRow[]): ModelRule[] {
  const rules: ModelRule[] = [];
  const passthroughIndex = new Map<string, number>();

  for (const row of rows) {
    const client = row.clientModel;
    const isWildcard = client.trim() === '*';
    const override =
      !isWildcard && (!row.upstreamModel || row.upstreamModel === client) ? '' : row.upstreamModel;

    if (isWildcard) {
      rules.push({
        matches: [],
        backendRefs: [{ name: row.backendName, modelNameOverride: override }],
      });
      continue;
    }

    const match = {
      headers: [{ name: 'x-ai-eg-model', type: 'Exact', value: client }],
    };

    // 同模型服务且均不改写（同名透传）的精确模型合并到同一条规则中，单服务可容纳至多 128 个模型。
    if (override === '' && row.backendName && client !== '') {
      const existingIndex = passthroughIndex.get(row.backendName);
      if (existingIndex !== undefined && (rules[existingIndex].matches?.length ?? 0) < 128) {
        rules[existingIndex].matches!.push(match);
        continue;
      }

      passthroughIndex.set(row.backendName, rules.length);
    }

    rules.push({
      matches: [match],
      backendRefs: [{ name: row.backendName, modelNameOverride: override }],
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
