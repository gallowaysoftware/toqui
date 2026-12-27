// As the server counts them (wholeCurrencies in backend/internal/booking/price.go):
// price_cents is whole units of these, and hundredths of every other.
const WHOLE = new Set([
  "JPY",
  "KRW",
  "VND",
  "CLP",
  "ISK",
  "PYG",
  "UGX",
  "XAF",
  "XOF",
  "XPF",
]);

const digitsOf = (currency: string) =>
  WHOLE.has(currency.toUpperCase()) ? 0 : 2;

/** A stored price for display, such as "$1,234.50"; the amount and the code where the currency has no known sign. */
export function formatPrice(
  cents: bigint,
  currency: string,
  locale: string | undefined,
): string {
  const digits = digitsOf(currency);
  const amount = Number(cents) / 10 ** digits;
  const places = {
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  };
  try {
    return new Intl.NumberFormat(locale, {
      style: "currency",
      currency: currency || "USD",
      ...places,
    }).format(amount);
  } catch {
    // Not a code Intl takes.
    return `${amount.toLocaleString(locale, places)} ${currency}`;
  }
}

/** A stored price as it is typed: "1234.50", and nothing for no price. */
export function priceText(cents: bigint, currency: string): string {
  return cents > 0n
    ? (Number(cents) / 10 ** digitsOf(currency)).toFixed(digitsOf(currency))
    : "";
}

// Two digits at most after the last mark are cents; groups of three are thousands.
const TYPED =
  /^(\d{1,10}|\d{1,3}([.,])\d{3}(?:\2\d{3}){0,2})(?:([.,])(\d{1,2}))?$/;

/** What was typed as a stored price; null for anything that is not one amount above zero. */
export function parsePrice(typed: string, currency: string): bigint | null {
  const [, whole, between, mark, fraction = ""] =
    TYPED.exec(typed.replace(/[\s'’]/g, "")) ?? [];
  if (!whole || (between && between === mark)) return null;
  const digits = digitsOf(currency);
  if (digits === 0 && Number(fraction) > 0) return null;
  const cents =
    BigInt(whole.replace(/[.,]/g, "")) * (digits ? 100n : 1n) +
    (digits ? BigInt(fraction.padEnd(2, "0")) : 0n);
  return cents > 0n ? cents : null;
}
