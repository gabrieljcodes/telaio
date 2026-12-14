import { useState, type FormEvent } from 'react';
import { useWorkbenchStore } from '../store/workbenchStore';
import { HalftoneLogo } from './HalftoneLogo';

export function AuthGate() {
  const [token, setToken] = useState('');
  const [busy, setBusy] = useState(false);
  const authError = useWorkbenchStore((s) => s.authError);
  const login = useWorkbenchStore((s) => s.login);

  const onSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!token.trim() || busy) return;
    setBusy(true);
    try {
      await login(token.trim());
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="min-h-screen w-full bg-[#09090B] text-[#F2F2F2] flex items-center justify-center p-6 stage-dot-grid">
      <main className="w-full max-w-[380px] bg-[#0F0F12] border border-[#222228] rounded-[3px] p-6">
        <div className="flex items-center justify-between border-b border-[#222228] pb-4 mb-5">
          <div className="flex items-center gap-2.5">
            <HalftoneLogo size={22} />
            <h1 className="font-mono text-[15px] font-semibold tracking-tight text-[#F2F2F2]">telaio</h1>
          </div>
          <span className="font-mono text-[10px] tracking-[0.08em] uppercase px-2 py-0.5 border border-[#222228] bg-[#16161A] text-[#8A8A93] rounded-[2px]">
            AUTH GATE
          </span>
        </div>

        <p className="font-mono text-[11px] uppercase tracking-[0.06em] text-[#8A8A93] mb-4">
          Enter the server token to establish an HttpOnly studio session.
        </p>

        <form onSubmit={onSubmit} className="space-y-4">
          <div>
            <label
              htmlFor="telaio-auth-token"
              className="block font-mono text-[10px] uppercase tracking-[0.08em] text-[#8A8A93] mb-1.5"
            >
              ACCESS TOKEN
            </label>
            <input
              id="telaio-auth-token"
              type="password"
              autoComplete="current-password"
              required
              value={token}
              onChange={(e) => setToken(e.target.value)}
              placeholder="••••••••••••"
              className="w-full h-9 px-3 font-mono text-[12px] tela-input"
            />
          </div>

          {authError && (
            <div
              role="alert"
              className="px-2.5 py-2 border border-[#F87171]/40 bg-[#16161A] text-[#F87171] font-mono text-[11px] rounded-[2px]"
            >
              {authError}
            </div>
          )}

          <button
            type="submit"
            disabled={busy || !token.trim()}
            className="w-full h-9 bg-[#F2F2F2] text-[#09090B] hover:bg-white disabled:opacity-40 font-mono text-[11px] font-semibold uppercase tracking-[0.08em] rounded-[3px] cursor-pointer"
          >
            {busy ? 'AUTHENTICATING...' : 'AUTHENTICATE'}
          </button>
        </form>
      </main>
    </div>
  );
}
