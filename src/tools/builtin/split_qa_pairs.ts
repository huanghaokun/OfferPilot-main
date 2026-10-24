// tools/split-qa.ts
import type { ToolDefinition } from '../types.js';

interface SplitQaInput {
  transcript: string;
  format?: 'labeled' | 'raw' | 'auto';
}

interface QaPair {
  index: number;
  question: string;
  answer: string;
  startOffset: number;
  endOffset: number;
}

interface SplitQaOutput {
  pairs: QaPair[];
  totalQuestions: number;
  format: string;
}

export const splitQaTool: Tool<SplitQaInput, SplitQaOutput> = {
  name: 'split_qa_pairs',
  description: '从面试文字稿中识别并拆分出问答对。支持带标签格式（面试官:/候选人:）和无标签的原始对话格式。',
  parameters: {
    type: 'object',
    properties: {
      transcript: { type: 'string', description: '面试文字稿全文' },
      format: {
        type: 'string',
        enum: ['labeled', 'raw', 'auto'],
        description: '文稿格式。labeled=有角色标签，raw=无标签纯文本，auto=自动检测',
      },
    },
    required: ['transcript'],
  },

  async execute(input, ctx): Promise<ToolResult<SplitQaOutput>> {
    const { transcript, format = 'auto' } = input; // 解构输入参数，设置默认格式为 'auto',transcript 为面试文字稿全文

    if (!transcript || transcript.length < 50) {
      return { success: false, error: { code: 'input_error', message: '文字稿内容过短，无法拆分' } };
    }

    const detectedFormat = format === 'auto' ? detectFormat(transcript) : format;

    let pairs: QaPair[];
    if (detectedFormat === 'labeled') {
      pairs = splitLabeled(transcript);
    } else {
      // 无标签格式需要调用 LLM 辅助识别
      pairs = await splitWithLLM(transcript, ctx.queryEngine);
    }

    return {
      success: true,
      data: { pairs, totalQuestions: pairs.length, format: detectedFormat },
    };
  },
};

function detectFormat(text: string): 'labeled' | 'raw' {// 这个函数用于检测文本的格式，判断是带角色标签的格式还是无标签的原始文本格式
  const labelPatterns = [/面试官[：:]/, /候选人[：:]/, /Q[：:]/, /A[：:]/i, /Interviewer:/i];
  const matches = labelPatterns.filter(p => p.test(text));//filter 用于筛选出在文本中匹配的模式,p => p.test(text)的用法是 参数=>返回值
  return matches.length >= 2 ? 'labeled' : 'raw';
}

function splitLabeled(text: string): QaPair[] {
  // 按角色标签切分
  const segments = text.split(/(?=(?:面试官|候选人|Q|A|Interviewer|Candidate)[：:])/i);
  const pairs: QaPair[] = [];
  let currentQ = '';
  let startOffset = 0;

  for (const seg of segments) {
    if (/^(?:面试官|Q|Interviewer)[：:]/i.test(seg)) {
      currentQ = seg.replace(/^(?:面试官|Q|Interviewer)[：:]\s*/i, '').trim();
      startOffset = text.indexOf(seg);
    } else if (/^(?:候选人|A|Candidate)[：:]/i.test(seg) && currentQ) {
      const answer = seg.replace(/^(?:候选人|A|Candidate)[：:]\s*/i, '').trim();
      pairs.push({
        index: pairs.length + 1,
        question: currentQ,
        answer,
        startOffset,
        endOffset: text.indexOf(seg) + seg.length,
      });
      currentQ = '';
    }
  }

  return pairs;
}

async function splitWithLLM(text: string, queryEngine: QueryEngine): Promise<QaPair[]> {
  const response = await queryEngine.query({
    task: 'split_qa',
    messages: [{
      role: 'user',
      content: `请从以下面试文字稿中识别出所有问答对。输出JSON数组，每项包含 question 和 answer 字段。

文字稿：
${text.slice(0, 8000)}`,
    }],
    systemPrompt: '你是一个面试稿解析器。只输出JSON，不加任何解释。',
    temperature: 0,
  });

  const parsed = JSON.parse(response.content ?? '[]');
  return parsed.map((item: any, i: number) => ({
    index: i + 1,
    question: item.question,
    answer: item.answer,
    startOffset: 0,
    endOffset: 0,
  }));
}