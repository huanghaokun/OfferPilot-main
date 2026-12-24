'use client';

import { useState, useRef, useCallback } from 'react';
import { Send, Sparkles } from 'lucide-react';

interface Props {
  onSend: (message: string) => void;
  disabled?: boolean;
}

export function ChatInput({ onSend, disabled }: Props) {
  const [input, setInput] = useState('');
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  const handleSubmit = useCallback(() => {
    if (!input.trim() || disabled) return;
    onSend(input.trim());
    setInput('');
    if (textareaRef.current) {
      textareaRef.current.style.height = 'auto';
    }
  }, [input, disabled, onSend]);

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      handleSubmit();
    }
  };

  const handleInput = (e: React.ChangeEvent<HTMLTextAreaElement>) => {
    setInput(e.target.value);
    const el = e.target;
    el.style.height = 'auto';
    el.style.height = Math.min(el.scrollHeight, 160) + 'px';
  };

  return (
    <div className="border-t border-slate-200/80 bg-white/80 backdrop-blur-sm px-4 py-4">
      <div className="mx-auto max-w-3xl">
        <div className="flex items-end gap-2 rounded-2xl border border-slate-200 bg-white shadow-card px-3 py-2 focus-within:border-accent/50 focus-within:shadow-glow transition-all">
          <textarea
            ref={textareaRef}
            value={input}
            onChange={handleInput}
            onKeyDown={handleKeyDown}
            placeholder="输入面试题或你的回答..."
            disabled={disabled}
            rows={1}
            className="flex-1 resize-none border-0 bg-transparent px-2 py-2 text-sm text-slate-700 placeholder-slate-400 outline-none disabled:opacity-50"
          />

          <button
            onClick={handleSubmit}
            disabled={disabled || !input.trim()}
            className="flex h-9 w-9 items-center justify-center rounded-lg bg-accent text-white shadow-sm hover:bg-accent-dark disabled:opacity-30 disabled:shadow-none transition-all"
          >
            {disabled ? (
              <Sparkles size={16} className="animate-pulse-slow" />
            ) : (
              <Send size={15} />
            )}
          </button>
        </div>

        <p className="mt-2 text-center text-[11px] text-slate-400">
          Shift+Enter 换行 · 回答越详细，诊断越精准
        </p>
      </div>
    </div>
  );
}
