import { NativeModules, TurboModuleRegistry } from "react-native";
import type { Checkout } from "@bookmyseat/types";
import { colors } from "@/theme/theme";

/**
 * react-native-razorpay is a native module: it exists in an EAS development
 * build, not in Expo Go. Check before requiring it, because the package
 * touches the native module as soon as it's imported.
 */
export function razorpayAvailable(): boolean {
  try {
    return !!(TurboModuleRegistry.get("RNRazorpayCheckout") ?? NativeModules.RNRazorpayCheckout);
  } catch {
    return false;
  }
}

export type PayOutcome =
  | { kind: "paid"; paymentId: string; signature: string }
  | { kind: "dismissed" }
  | { kind: "failed"; message: string }
  | { kind: "unavailable" };

type RazorpayModule = { default: { open: (o: Record<string, unknown>) => Promise<{ razorpay_payment_id: string; razorpay_signature?: string }> } };

export async function payWithRazorpay(co: Checkout, phone?: string): Promise<PayOutcome> {
  if (!razorpayAvailable()) return { kind: "unavailable" };
  // eslint-disable-next-line @typescript-eslint/no-require-imports
  const RazorpayCheckout = (require("react-native-razorpay") as RazorpayModule).default;
  try {
    const r = await RazorpayCheckout.open({
      key: co.key_id,
      order_id: co.order_id,
      amount: co.amount_paise,
      currency: co.currency,
      name: co.name,
      description: co.description,
      prefill: phone ? { contact: phone } : undefined,
      theme: { color: colors.primary },
    });
    if (!r.razorpay_signature) return { kind: "failed", message: "Payment response was incomplete" };
    return { kind: "paid", paymentId: r.razorpay_payment_id, signature: r.razorpay_signature };
  } catch (e) {
    const err = e as { code?: number; description?: string };
    // Razorpay reports a user cancel as code 0 (Android) or 2 (iOS).
    if (err.code === 0 || err.code === 2) return { kind: "dismissed" };
    return { kind: "failed", message: err.description ?? "Payment failed" };
  }
}
