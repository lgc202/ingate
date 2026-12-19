import type { AIProvider } from './resourceTypes';

export type { AIProvider };

export interface AIProviderPreset {
  id: string;
  label: string;
  provider: AIProvider;
  baseURL: string;
  authHeader?: string;
  authPrefix?: string;
}

export const aiProviderLabels: Record<AIProvider, string> = {
  openai: 'OpenAI 兼容',
  anthropic: 'Anthropic (Messages)',
};

export const aiProviderPresets: readonly AIProviderPreset[] = [
  {
    id: 'anthropic',
    label: 'Anthropic (Claude)',
    provider: 'anthropic',
    baseURL: 'https://api.anthropic.com/v1',
    authHeader: 'x-api-key',
    authPrefix: '',
  },
  {
    id: 'openai',
    label: 'OpenAI 官方',
    provider: 'openai',
    baseURL: 'https://api.openai.com/v1',
  },
  {
    id: 'deepseek',
    label: 'DeepSeek',
    provider: 'openai',
    baseURL: 'https://api.deepseek.com/',
  },
  {
    id: 'dashscope',
    label: '阿里云百炼（通义千问）',
    provider: 'openai',
    baseURL: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
  },
  {
    id: 'volcengine',
    label: '火山方舟（豆包）',
    provider: 'openai',
    baseURL: 'https://ark.cn-beijing.volces.com/api/v3',
  },
  {
    id: 'zhipu',
    label: '智谱 AI（GLM）',
    provider: 'openai',
    baseURL: 'https://open.bigmodel.cn/api/paas/v4',
  },
  {
    id: 'moonshot',
    label: 'Moonshot（Kimi）',
    provider: 'openai',
    baseURL: 'https://api.moonshot.cn/v1',
  },
  {
    id: 'gemini',
    label: 'Google Gemini（OpenAI 兼容）',
    provider: 'openai',
    baseURL: 'https://generativelanguage.googleapis.com/v1beta/openai',
  },
  {
    id: 'openrouter',
    label: 'OpenRouter',
    provider: 'openai',
    baseURL: 'https://openrouter.ai/api/v1',
  },
  {
    id: 'siliconflow',
    label: '硅基流动（SiliconFlow）',
    provider: 'openai',
    baseURL: 'https://api.siliconflow.cn/v1',
  },
  {
    id: 'groq',
    label: 'Groq',
    provider: 'openai',
    baseURL: 'https://api.groq.com/openai/v1',
  },
];

export function normalizeAIProvider(name?: string | null): AIProvider {
  return name?.toLowerCase() === 'anthropic' ? 'anthropic' : 'openai';
}

export function findAIProviderPreset(id: string): AIProviderPreset | undefined {
  return aiProviderPresets.find((item) => item.id === id);
}
