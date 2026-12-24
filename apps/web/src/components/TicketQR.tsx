import QRCode from "qrcode";

/**
 * Server-rendered QR of the signed ticket token. The token is base64url text
 * produced by our API, and the SVG comes from the qrcode library, so it is
 * safe to inline.
 */
export async function TicketQR({ token, size = 220 }: { token: string; size?: number }) {
  const svg = await QRCode.toString(token, { type: "svg", errorCorrectionLevel: "M", margin: 1, width: size });
  return (
    <div
      role="img"
      aria-label="Ticket QR code"
      className="mx-auto rounded-btn bg-white p-2"
      style={{ width: size + 16 }}
      dangerouslySetInnerHTML={{ __html: svg }}
    />
  );
}
