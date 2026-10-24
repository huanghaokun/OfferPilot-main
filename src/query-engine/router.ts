import type { LLMProvider } from './types.js';

export interface ProviderConfig {
  provider: LLMProvider;
  models: string[];
  defaultModel: string;
}

export class ProviderRouter {
  private configs: ProviderConfig[] = [];
  private modelMap = new Map<string, LLMProvider>();

  register(config: ProviderConfig): void {
    this.configs.push(config);// 将新的提供者配置添加到配置列表中
    for (const model of config.models) { // 遍历配置中的模型列表，将每个模型与提供者关联起来
      this.modelMap.set(model, config.provider); // 将模型与提供者关联到映射中
    }
  }

  //resolve 方法用于根据模型名称或提供者名称解析出对应的提供者和模型配置
  resolve(modelOrProvider?: string): { provider: LLMProvider; model: string } {
    if (modelOrProvider) {
      const byModel = this.modelMap.get(modelOrProvider);
      if (byModel) {
        return { provider: byModel, model: modelOrProvider };
      }

      const byName = this.configs.find((c) => c.provider.name === modelOrProvider);
      if (byName) {
        return { provider: byName.provider, model: byName.defaultModel };
      }
    }

    if (this.configs.length === 0) {
      throw new Error('No providers registered. Configure at least one LLM provider (set ANTHROPIC_API_KEY, OPENAI_API_KEY, or DEEPSEEK_API_KEY).');
    }

    const first = this.configs[0];
    return { provider: first.provider, model: first.defaultModel };
  }

  listProviders(): string[] {
    return this.configs.map((c) => c.provider.name);
  }
}
