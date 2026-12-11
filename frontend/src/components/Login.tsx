import { useState, type FormEvent } from 'react';
import { ArrowRight, Eye, EyeOff, KeyRound, LockKeyhole, Mail, ShieldCheck, UserPlus } from 'lucide-react';
import { login, register } from '@/lib/api';
import { useStore } from '@/store/useStore';

type Mode = 'login' | 'register';

export function Login({ onSuccess, onDemo }: { onSuccess: () => void; onDemo: () => void }) {
  const setAuth = useStore((state) => state.setAuth);
  const [mode, setMode] = useState<Mode>('login');
  const [email, setEmail] = useState('admin@xau.local');
  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const switchMode = (next: Mode) => {
    setMode(next);
    setError('');
    setConfirmPassword('');
    if (next === 'register') setEmail('');
  };

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setError('');
    if (!email || !password) { setError('Enter both email and password.'); return; }
    if (mode === 'register') {
      if (password.length < 8) { setError('Use at least 8 characters for your password.'); return; }
      if (password !== confirmPassword) { setError('Passwords do not match.'); return; }
    }
    setBusy(true);
    try {
      const result = mode === 'register'
        ? await register(email, password)
        : await login(email, password);
      setAuth(result.token, result.user);
      onSuccess();
    } catch (err) {
      setError(err instanceof Error ? err.message : `${mode === 'register' ? 'Registration' : 'Login'} failed`);
    } finally {
      setBusy(false);
    }
  };

  const registering = mode === 'register';

  return (
    <div className="flex min-h-[calc(100vh-8rem)] items-center justify-center px-3 py-8">
      <div className="w-full max-w-sm animate-slide-up rounded-2xl border border-line bg-panel p-6 shadow-panel sm:p-8">
        <div className="mb-6 flex flex-col items-center text-center">
          <span className="flex h-12 w-12 items-center justify-center rounded-xl border border-gold/40 bg-gold/10 text-gold">
            {registering ? <UserPlus size={22} /> : <KeyRound size={22} />}
          </span>
          <h1 className="mt-4 text-xl font-bold text-fg">
            {registering ? 'Create your Aurum account' : 'Sign in to Aurum'}
          </h1>
          <p className="mt-1 text-xs text-muted">
            {registering ? 'Start tracking live XAUUSD signals.' : 'Live XAUUSD signal intelligence.'}
          </p>
        </div>

        <form onSubmit={(event) => void submit(event)} className="space-y-4">
          <label className="block">
            <span className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wider text-muted">Email</span>
            <span className="relative block">
              <Mail size={15} className="absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
              <input
                type="email"
                autoComplete="username"
                value={email}
                onChange={(event) => setEmail(event.target.value)}
                className="w-full rounded-lg border border-line bg-elevated py-2.5 pl-9 pr-3 text-sm text-fg outline-none transition-colors focus:border-gold/60"
                placeholder="you@example.com"
              />
            </span>
          </label>

          <label className="block">
            <span className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wider text-muted">Password</span>
            <span className="relative block">
              <LockKeyhole size={15} className="absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
              <input
                type={showPassword ? 'text' : 'password'}
                autoComplete={registering ? 'new-password' : 'current-password'}
                value={password}
                onChange={(event) => setPassword(event.target.value)}
                className="w-full rounded-lg border border-line bg-elevated py-2.5 pl-9 pr-10 text-sm text-fg outline-none transition-colors focus:border-gold/60"
                placeholder={registering ? 'At least 8 characters' : '••••••••'}
              />
              <button type="button" onClick={() => setShowPassword((value) => !value)} aria-label={showPassword ? 'Hide password' : 'Show password'}
                className="absolute right-3 top-1/2 -translate-y-1/2 text-muted hover:text-fg">
                {showPassword ? <EyeOff size={15} /> : <Eye size={15} />}
              </button>
            </span>
          </label>

          {registering && (
            <label className="block">
              <span className="mb-1.5 block text-[11px] font-semibold uppercase tracking-wider text-muted">Confirm password</span>
              <span className="relative block">
                <LockKeyhole size={15} className="absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
                <input
                  type={showPassword ? 'text' : 'password'}
                  autoComplete="new-password"
                  value={confirmPassword}
                  onChange={(event) => setConfirmPassword(event.target.value)}
                  className="w-full rounded-lg border border-line bg-elevated py-2.5 pl-9 pr-3 text-sm text-fg outline-none transition-colors focus:border-gold/60"
                  placeholder="Repeat your password"
                />
              </span>
            </label>
          )}

          {error && (
            <div className="rounded-lg border border-bear/40 bg-bear/10 px-3 py-2 text-xs text-bear" role="alert">
              {error}
            </div>
          )}

          <button type="submit" disabled={busy}
            className="flex w-full items-center justify-center gap-2 rounded-lg border border-gold/50 bg-gold py-2.5 text-sm font-bold text-[#16120a] transition-colors hover:bg-gold/90 disabled:opacity-60">
            {busy ? (registering ? 'Creating account…' : 'Signing in…') : (registering ? 'Create account' : 'Sign in')} <ArrowRight size={15} />
          </button>
        </form>

        <div className="mt-5 border-t border-line pt-4 text-center">
          <button type="button" onClick={() => switchMode(registering ? 'login' : 'register')}
            className="w-full rounded-lg border border-line bg-elevated py-2 text-xs font-semibold text-fg transition-colors hover:border-gold/40 hover:text-gold">
            {registering ? 'Already registered? Sign in' : 'Need an account? Register'}
          </button>
          <p className="mt-3 flex items-center justify-center gap-1.5 text-[11px] text-muted">
            <ShieldCheck size={13} /> {registering ? 'New accounts have viewer access.' : 'Explore read-only data without an account.'}
          </p>
          <button type="button" onClick={onDemo}
            className="mt-3 w-full rounded-lg border border-line bg-elevated py-2 text-xs font-semibold text-fg transition-colors hover:border-gold/40 hover:text-gold">
            Continue in read-only demo mode
          </button>
        </div>
      </div>
    </div>
  );
}
