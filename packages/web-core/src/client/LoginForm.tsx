"use client";

import { useEffect, useRef, useState, type FormEvent } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { apiErrorCode, apiErrorMessage } from "@bookmyseat/types";
import { safeNext } from "../config";

type Props = {
  title: string;
  subtitle?: string;
  afterLoginPath: string;
};

/**
 * Phone → OTP login. Uses only theme token classes (bg-primary, text-ink,
 * rounded-btn …) so each app's tokens.css controls the look.
 */
export function LoginForm({ title, subtitle, afterLoginPath }: Props) {
  const router = useRouter();
  const params = useSearchParams();
  const [step, setStep] = useState<"phone" | "otp">("phone");
  const [phone, setPhone] = useState("");
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [resendIn, setResendIn] = useState(0);
  const otpRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (resendIn <= 0) return;
    const t = setTimeout(() => setResendIn((s) => s - 1), 1000);
    return () => clearTimeout(t);
  }, [resendIn]);

  useEffect(() => {
    if (step === "otp") otpRef.current?.focus();
  }, [step]);

  async function sendOtp(e?: FormEvent) {
    e?.preventDefault();
    setError(null);
    if (!/^[6-9]\d{9}$/.test(phone)) {
      setError("Enter a valid 10-digit mobile number");
      return;
    }
    setBusy(true);
    try {
      const res = await fetch("/api/auth/otp/send", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ phone }),
      });
      const body = await res.json().catch(() => ({}));
      if (!res.ok) {
        const retry = (body?.error?.details?.retry_after_seconds as number | undefined) ?? 0;
        if (apiErrorCode(body) === "otp_cooldown") {
          setStep("otp");
          setResendIn(retry);
          return;
        }
        setError(apiErrorMessage(body));
        return;
      }
      setStep("otp");
      setCode("");
      setResendIn(body.resend_after_seconds ?? 30);
    } catch {
      setError("Network error. Check your connection.");
    } finally {
      setBusy(false);
    }
  }

  async function verify(e: FormEvent) {
    e.preventDefault();
    setError(null);
    if (!/^\d{6}$/.test(code)) {
      setError("Enter the 6-digit OTP");
      return;
    }
    setBusy(true);
    try {
      const res = await fetch("/api/auth/otp/verify", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ phone, code }),
      });
      const body = await res.json().catch(() => ({}));
      if (!res.ok) {
        const left = body?.error?.details?.attempts_left as number | undefined;
        setError(left !== undefined ? `Incorrect OTP. ${left} attempt${left === 1 ? "" : "s"} left.` : apiErrorMessage(body));
        return;
      }
      router.replace(safeNext(params.get("next"), afterLoginPath));
      router.refresh();
    } catch {
      setError("Network error. Check your connection.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="w-full max-w-sm rounded-card border border-line bg-surface p-6 shadow-card sm:p-8">
      <h1 className="text-xl font-semibold text-ink">{title}</h1>
      {subtitle && <p className="mt-1 text-sm text-muted">{subtitle}</p>}

      {step === "phone" ? (
        <form onSubmit={sendOtp} className="mt-6 space-y-4" noValidate>
          <label className="block">
            <span className="text-sm font-medium text-ink">Mobile number</span>
            <div className="mt-1.5 flex overflow-hidden rounded-btn border border-line bg-surface focus-within:border-primary focus-within:ring-2 focus-within:ring-primary/20">
              <span className="flex items-center border-r border-line bg-bg px-3 text-sm text-muted">+91</span>
              <input
                inputMode="numeric"
                autoComplete="tel-national"
                maxLength={10}
                value={phone}
                onChange={(e) => setPhone(e.target.value.replace(/\D/g, "").slice(0, 10))}
                className="w-full px-3 py-2.5 text-base text-ink outline-none"
                placeholder="98765 43210"
                aria-label="10-digit mobile number"
                autoFocus
              />
            </div>
          </label>
          {error && <p role="alert" className="text-sm text-danger">{error}</p>}
          <button
            type="submit"
            disabled={busy}
            className="w-full rounded-btn bg-primary px-4 py-2.5 font-medium text-primary-fg transition hover:bg-primary-hover disabled:opacity-60"
          >
            {busy ? "Sending…" : "Get OTP"}
          </button>
        </form>
      ) : (
        <form onSubmit={verify} className="mt-6 space-y-4" noValidate>
          <p className="text-sm text-muted">
            OTP sent to <span className="font-medium text-ink">+91 {phone}</span>{" "}
            <button type="button" className="text-primary underline-offset-2 hover:underline" onClick={() => { setStep("phone"); setError(null); }}>
              Change
            </button>
          </p>
          <label className="block">
            <span className="text-sm font-medium text-ink">Enter OTP</span>
            <input
              ref={otpRef}
              inputMode="numeric"
              autoComplete="one-time-code"
              maxLength={6}
              value={code}
              onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
              className="mt-1.5 w-full rounded-btn border border-line px-3 py-2.5 text-center text-lg tracking-[0.5em] text-ink outline-none focus:border-primary focus:ring-2 focus:ring-primary/20"
              placeholder="••••••"
              aria-label="6-digit OTP"
            />
          </label>
          {error && <p role="alert" className="text-sm text-danger">{error}</p>}
          <button
            type="submit"
            disabled={busy}
            className="w-full rounded-btn bg-primary px-4 py-2.5 font-medium text-primary-fg transition hover:bg-primary-hover disabled:opacity-60"
          >
            {busy ? "Verifying…" : "Verify & continue"}
          </button>
          <button
            type="button"
            disabled={resendIn > 0 || busy}
            onClick={() => sendOtp()}
            className="w-full text-sm text-primary disabled:text-muted"
          >
            {resendIn > 0 ? `Resend OTP in ${resendIn}s` : "Resend OTP"}
          </button>
        </form>
      )}
    </div>
  );
}
