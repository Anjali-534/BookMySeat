"use client";

import { useState, type FormEvent } from "react";
import { apiErrorMessage, type KYCBundle } from "@bookmyseat/types";
import { browserApi } from "@bookmyseat/web-core/client";
import { btnCls, cardCls, input, netErrBody } from "@/components/InventoryForms";

const KYC_STATUS: Record<string, { label: string; cls: string }> = {
  draft: { label: "Not submitted", cls: "bg-bg text-muted" },
  submitted: { label: "Under review", cls: "bg-warning/10 text-warning" },
  verified: { label: "Approved", cls: "bg-success/10 text-success" },
  rejected: { label: "Not approved", cls: "bg-danger/10 text-danger" },
};

/**
 * KYC and payout bank accounts (owner only). Full PAN and account numbers are
 * sent once and never shown again: the API only returns the last 4 digits.
 * Any bank change puts payouts on hold until our team re-verifies it.
 */
export function KycPanel({ partnerId, initial }: { partnerId: string; initial: KYCBundle }) {
  const [bundle, setBundle] = useState(initial);
  const k = bundle.kyc;
  const status = KYC_STATUS[k?.status ?? "draft"] ?? KYC_STATUS.draft!;
  const onHold = bundle.payout.status === "on_hold";

  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <section className="space-y-4">
        <div className="flex items-center gap-3">
          <h2 className="text-lg font-semibold">KYC</h2>
          <span className={`rounded-full px-2.5 py-0.5 text-xs font-medium ${status.cls}`}>{status.label}</span>
        </div>
        {k?.status === "rejected" && k.reject_reason && (
          <p className="rounded-card bg-danger/10 px-4 py-3 text-sm text-danger">Reason: {k.reject_reason}. Fix it and submit again.</p>
        )}
        {k?.status !== "verified" && (
          <p className="text-sm text-muted">You can publish shows and events once your KYC is approved.</p>
        )}
        <KycForm partnerId={partnerId} bundle={bundle} onSaved={setBundle} />
      </section>

      <section className="space-y-4">
        <div className="flex items-center gap-3">
          <h2 className="text-lg font-semibold">Payout bank account</h2>
          <span className={`rounded-full px-2.5 py-0.5 text-xs font-medium ${onHold ? "bg-warning/10 text-warning" : "bg-success/10 text-success"}`}>
            Payouts {onHold ? "on hold" : "active"}
          </span>
        </div>
        {onHold && (
          <p className="rounded-card bg-warning/10 px-4 py-3 text-sm text-warning">
            {bundle.payout.hold_reason ?? "Bank details changed."} Settlements and payouts resume after our team re-verifies the account.
          </p>
        )}
        <ul className="space-y-2">
          {bundle.bank_accounts.map((a) => (
            <BankRow key={a.id} partnerId={partnerId} account={a} onSaved={setBundle} />
          ))}
        </ul>
        {bundle.bank_accounts.length < 5 && <AddBankForm partnerId={partnerId} onSaved={setBundle} first={bundle.bank_accounts.length === 0} />}
        <p className="text-xs text-muted">
          Any change here (new account, edit, or a different primary account) pauses payouts until re-verified, and we notify the owner by SMS and email.
        </p>
      </section>
    </div>
  );
}

function KycForm({ partnerId, bundle, onSaved }: { partnerId: string; bundle: KYCBundle; onSaved: (b: KYCBundle) => void }) {
  const k = bundle.kyc;
  const [legalName, setLegalName] = useState(k?.legal_name ?? "");
  const [pan, setPan] = useState("");
  const [gstin, setGstin] = useState(k?.gstin ?? "");
  const [address, setAddress] = useState(k?.legal_address ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    setSaved(false);
    const { data, error: err } = await browserApi
      .PUT("/api/v1/partner/{partnerId}/kyc", {
        params: { path: { partnerId } },
        body: { legal_name: legalName, pan, gstin, legal_address: address },
      })
      .catch(() => ({ data: undefined, error: netErrBody }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err));
    setPan("");
    setSaved(true);
    onSaved(data);
  }

  return (
    <form onSubmit={submit} className={cardCls}>
      <label className="block text-sm font-medium">
        Legal name (as on PAN)
        <input required minLength={2} maxLength={200} value={legalName} onChange={(e) => setLegalName(e.target.value)} className={input} />
      </label>
      <label className="block text-sm font-medium">
        PAN
        <input
          value={pan}
          onChange={(e) => setPan(e.target.value.toUpperCase())}
          placeholder={k?.pan_last4 ? `On file: ••••••${k.pan_last4}. Leave empty to keep it.` : "ABCDE1234F"}
          required={!k?.pan_last4}
          maxLength={12}
          autoComplete="off"
          className={`${input} font-mono`}
        />
      </label>
      <label className="block text-sm font-medium">
        GSTIN <span className="font-normal text-muted">(optional)</span>
        <input value={gstin} onChange={(e) => setGstin(e.target.value.toUpperCase())} maxLength={15} placeholder="07ABCDE1234F1Z5" className={`${input} font-mono`} />
        <span className="mt-1 block text-xs font-normal text-muted">Checked for format, state code and that it matches your PAN.</span>
      </label>
      <label className="block text-sm font-medium">
        Registered address
        <textarea required minLength={10} maxLength={500} rows={3} value={address} onChange={(e) => setAddress(e.target.value)} className={input} />
      </label>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      {saved && <p className="text-sm text-success">Submitted for review.</p>}
      <button disabled={busy} className={btnCls}>{busy ? "Submitting…" : k ? "Update & resubmit" : "Submit KYC"}</button>
      <p className="text-xs text-muted">Your PAN is stored encrypted. Only its last 4 characters are ever shown, including to our team.</p>
    </form>
  );
}

function AddBankForm({ partnerId, onSaved, first }: { partnerId: string; onSaved: (b: KYCBundle) => void; first: boolean }) {
  const [open, setOpen] = useState(first);
  const [holder, setHolder] = useState("");
  const [acct, setAcct] = useState("");
  const [ifsc, setIfsc] = useState("");
  const [primary, setPrimary] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const { data, error: err } = await browserApi
      .POST("/api/v1/partner/{partnerId}/bank-accounts", {
        params: { path: { partnerId } },
        body: { holder_name: holder, account_number: acct.replace(/\s/g, ""), ifsc, make_primary: primary },
      })
      .catch(() => ({ data: undefined, error: netErrBody }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err));
    setHolder("");
    setAcct("");
    setIfsc("");
    setOpen(false);
    onSaved(data);
  }

  if (!open) {
    return (
      <button type="button" onClick={() => setOpen(true)} className="text-sm text-primary">
        + Add a bank account
      </button>
    );
  }
  return (
    <form onSubmit={submit} className={cardCls}>
      <h3 className="font-medium">Add a bank account</h3>
      <label className="block text-sm font-medium">
        Account holder name
        <input required minLength={2} maxLength={120} value={holder} onChange={(e) => setHolder(e.target.value)} className={input} />
      </label>
      <div className="grid grid-cols-2 gap-3">
        <label className="block text-sm font-medium">
          Account number
          <input required inputMode="numeric" autoComplete="off" value={acct} onChange={(e) => setAcct(e.target.value)} maxLength={22} className={`${input} font-mono`} />
        </label>
        <label className="block text-sm font-medium">
          IFSC
          <input required value={ifsc} onChange={(e) => setIfsc(e.target.value.toUpperCase())} maxLength={11} placeholder="HDFC0001234" className={`${input} font-mono`} />
        </label>
      </div>
      {!first && (
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={primary} onChange={(e) => setPrimary(e.target.checked)} /> Use for payouts
        </label>
      )}
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      <button disabled={busy} className={btnCls}>{busy ? "Saving…" : "Save account"}</button>
    </form>
  );
}

function BankRow({
  partnerId,
  account: a,
  onSaved,
}: {
  partnerId: string;
  account: KYCBundle["bank_accounts"][number];
  onSaved: (b: KYCBundle) => void;
}) {
  const [editing, setEditing] = useState(false);
  const [holder, setHolder] = useState(a.holder_name);
  const [ifsc, setIfsc] = useState(a.ifsc);
  const [acct, setAcct] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const { data, error: err } = await browserApi
      .PUT("/api/v1/partner/{partnerId}/bank-accounts/{accountId}", {
        params: { path: { partnerId, accountId: a.id } },
        body: { holder_name: holder, ifsc, account_number: acct.replace(/\s/g, "") },
      })
      .catch(() => ({ data: undefined, error: netErrBody }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err));
    setEditing(false);
    setAcct("");
    onSaved(data);
  }

  async function makePrimary() {
    setBusy(true);
    setError(null);
    const { data, error: err } = await browserApi
      .POST("/api/v1/partner/{partnerId}/bank-accounts/{accountId}/primary", { params: { path: { partnerId, accountId: a.id } } })
      .catch(() => ({ data: undefined, error: netErrBody }));
    setBusy(false);
    if (!data) return setError(apiErrorMessage(err));
    onSaved(data);
  }

  return (
    <li className="rounded-card border border-line bg-surface p-4 shadow-card">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <p className="font-medium">
            {a.holder_name} <span className="font-mono text-muted">••••{a.account_last4}</span>
          </p>
          <p className="text-xs text-muted">IFSC {a.ifsc}</p>
        </div>
        <div className="flex items-center gap-3 text-sm">
          {a.is_primary ? (
            <span className="rounded-full bg-primary/10 px-2 py-0.5 text-xs font-medium text-primary">Payout account</span>
          ) : (
            <button type="button" disabled={busy} onClick={makePrimary} className="text-primary">Use for payouts</button>
          )}
          <button type="button" onClick={() => setEditing((v) => !v)} className="text-muted hover:text-ink">{editing ? "Close" : "Edit"}</button>
        </div>
      </div>
      {editing && (
        <form onSubmit={save} className="mt-3 space-y-3">
          <input aria-label="Account holder name" required value={holder} onChange={(e) => setHolder(e.target.value)} className={input} />
          <div className="grid grid-cols-2 gap-3">
            <input aria-label="New account number" placeholder="Account number (empty = keep)" value={acct} onChange={(e) => setAcct(e.target.value)} className={`${input} font-mono`} />
            <input aria-label="IFSC" required value={ifsc} onChange={(e) => setIfsc(e.target.value.toUpperCase())} className={`${input} font-mono`} />
          </div>
          <button disabled={busy} className={btnCls}>{busy ? "Saving…" : "Save changes"}</button>
        </form>
      )}
      {error && <p role="alert" className="mt-2 text-sm text-danger">{error}</p>}
    </li>
  );
}
