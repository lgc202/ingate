export type AISchemaName = 'OpenAI' | 'Anthropic';

export interface AIProviderPreset {
  id: string;
  label: string;
  schema: AISchemaName;
  baseURL: string;
  authHeader?: string;
  authPrefix?: string;
}

export const aiSchemaLabels: Record<AISchemaName, string> = {
  OpenAI: 'OpenAI 兼容',
  Anthropic: 'Anthropic (Messages)',
};

export const aiProviderPresets: readonly AIProviderPreset[] = [
  {
    id: 'anthropic',
    label: 'Anthropic (Claude)',
    schema: 'Anthropic',
    baseURL: 'https://api.anthropic.com/v1',
    authHeader: 'x-api-key',
    authPrefix: '',
  },
  {
    id: 'openai',
    label: 'OpenAI 官方',
    schema: 'OpenAI',
    baseURL: 'https://api.openai.com/v1',
  },
  {
    id: 'deepseek',
    label: 'DeepSeek',
    schema: 'OpenAI',
    baseURL: 'https://api.deepseek.com/',
  },
  {
    id: 'dashscope',
    label: '阿里云百炼（通义千问）',
    schema: 'OpenAI',
    baseURL: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
  },
  {
    id: 'volcengine',
    label: '火山方舟（豆包）',
    schema: 'OpenAI',
    baseURL: 'https://ark.cn-beijing.volces.com/api/v3',
  },
  {
    id: 'zhipu',
    label: '智谱 AI（GLM）',
    schema: 'OpenAI',
    baseURL: 'https://open.bigmodel.cn/api/paas/v4',
  },
  {
    id: 'moonshot',
    label: 'Moonshot（Kimi）',
    schema: 'OpenAI',
    baseURL: 'https://api.moonshot.cn/v1',
  },
  {
    id: 'gemini',
    label: 'Google Gemini（OpenAI 兼容）',
    schema: 'OpenAI',
    baseURL: 'https://generativelanguage.googleapis.com/v1beta/openai',
  },
  {
    id: 'openrouter',
    label: 'OpenRouter',
    schema: 'OpenAI',
    baseURL: 'https://openrouter.ai/api/v1',
  },
  {
    id: 'siliconflow',
    label: '硅基流动（SiliconFlow）',
    schema: 'OpenAI',
    baseURL: 'https://api.siliconflow.cn/v1',
  },
  {
    id: 'groq',
    label: 'Groq',
    schema: 'OpenAI',
    baseURL: 'https://api.groq.com/openai/v1',
  },
];

export function normalizeAISchemaName(name?: string | null): AISchemaName {
  return name === 'Anthropic' ? 'Anthropic' : 'OpenAI';
}

export function findAIProviderPreset(id: string): AIProviderPreset | undefined {
  return aiProviderPresets.find((item) => item.id === id);
}
