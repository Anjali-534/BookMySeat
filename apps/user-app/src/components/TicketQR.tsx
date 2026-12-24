import { useMemo } from "react";
import { View } from "react-native";
import QRCode from "qrcode";

/**
 * Renders the signed ticket token as a QR code with plain Views (no native
 * SVG module needed, so it works in Expo Go). Dark modules in a row are merged
 * into one View per run to keep the view count low.
 */
export function TicketQR({ token, size = 220 }: { token: string; size?: number }) {
  const { n, runs } = useMemo(() => {
    const qr = QRCode.create(token, { errorCorrectionLevel: "M" });
    const n = qr.modules.size;
    const runs: { r: number; c: number; len: number }[] = [];
    for (let r = 0; r < n; r++) {
      let c = 0;
      while (c < n) {
        if (qr.modules.get(r, c)) {
          const start = c;
          while (c < n && qr.modules.get(r, c)) c++;
          runs.push({ r, c: start, len: c - start });
        } else c++;
      }
    }
    return { n, runs };
  }, [token]);

  const quiet = 2; // quiet-zone modules on each side
  const cell = size / (n + quiet * 2);
  return (
    <View accessibilityRole="image" accessibilityLabel="Ticket QR code" style={{ width: size, height: size, backgroundColor: "#fff" }}>
      {runs.map((run, i) => (
        <View
          key={i}
          style={{
            position: "absolute",
            left: (run.c + quiet) * cell,
            top: (run.r + quiet) * cell,
            width: run.len * cell + 0.5, // overlap a hair so runs don't show seams
            height: cell + 0.5,
            backgroundColor: "#000",
          }}
        />
      ))}
    </View>
  );
}
