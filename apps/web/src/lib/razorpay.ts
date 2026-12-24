"use client";

import type { Checkout } from "@bookmyseat/types";

// Minimal typing for Razorpay Standard Checkout (checkout.js).
type RazorpaySuccess = { razorpay_payment_id: string; razorpay_order_id: string; razorpay_signature: string };
type RazorpayOptions = {
  key: string;
  order_id: string;
  amount: number;
  currency: string;
  name: string;
  description: string;
  prefill?: { contact?: string };
  theme?: { color?: string };
  handler: (r: RazorpaySuccess) => void;
  modal?: { ondismiss?: () => void };
};
type RazorpayInstance = { open: () => void; on: (event: string, cb: (r: unknown) => void) => void };
declare global {
  interface Window {
    Razorpay?: new (o: RazorpayOptions) => RazorpayInstance;
  }
}

let loading: Promise<boolean> | null = null;

function loadScript(): Promise<boolean> {
  if (typeof window === "undefined") return Promise.resolve(false);
  if (window.Razorpay) return Promise.resolve(true);
  loading ??= new Promise((resolve) => {
    const s = document.createElement("script");
    s.src = "https://checkout.razorpay.com/v1/checkout.js";
    s.async = true;
    s.onload = () => resolve(true);
    s.onerror = () => {
      loading = null;
      resolve(false);
    };
    document.body.appendChild(s);
  });
  return loading;
}

export type PayOutcome = { kind: "paid"; paymentId: string; signature: string } | { kind: "dismissed" } | { kind: "unavailable" };

/** Opens Razorpay Checkout for an order and resolves when it closes. */
export async function openRazorpay(co: Checkout, phone?: string): Promise<PayOutcome> {
  if (!(await loadScript()) || !window.Razorpay) return { kind: "unavailable" };
  const Rzp = window.Razorpay;
  return new Promise((resolve) => {
    const rzp = new Rzp({
      key: co.key_id,
      order_id: co.order_id,
      amount: co.amount_paise,
      currency: co.currency,
      name: co.name,
      description: co.description,
      prefill: phone ? { contact: phone } : undefined,
      theme: { color: "#5b3df5" },
      handler: (r) => resolve({ kind: "paid", paymentId: r.razorpay_payment_id, signature: r.razorpay_signature }),
      modal: { ondismiss: () => resolve({ kind: "dismissed" }) },
    });
    rzp.open();
  });
}
