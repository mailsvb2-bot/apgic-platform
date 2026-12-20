// Display persisted minor units without rounding or assuming two decimals.
// This formats observations only; booking, bank and ledger amounts are unchanged.
export function formatFinanceMinor(raw: number | string, currency: string, currencyDisplay: "code" | "symbol" = "code"): string {
  const amount = BigInt(raw);
  const absolute = amount < 0n ? -amount : amount;
  const formatter = new Intl.NumberFormat("ru-RU", { style: "currency", currency, currencyDisplay });
  const digits = formatter.resolvedOptions().maximumFractionDigits ?? 2;
  const scale = 10n ** BigInt(digits);
  const fraction = String(absolute % scale).padStart(digits, "0");
  const rendered = formatter.formatToParts(absolute / scale).map(part =>
    part.type === "fraction" ? fraction : part.type === "literal" && /^\s+$/.test(part.value) ? " " : part.value,
  ).join("");
  return (amount < 0n ? "−" : "") + rendered;
}
