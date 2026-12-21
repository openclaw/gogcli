export interface BotDetectionResult {
  isBot: boolean;
  botType: string | null;
}

// Prefixes are a heuristic. Check the Gmail proxy first.
const APPLE_RELAY_PREFIXES = [
  "17.", // Apple corporate
  "104.28.", // Cloudflare for Apple
];

export function detectBot(
  userAgent: string,
  ip: string,
  timeSinceDeliveryMs: number | null,
): BotDetectionResult {
  if (userAgent.includes("GoogleImageProxy")) {
    return { isBot: false, botType: "gmail_proxy" };
  }

  if (APPLE_RELAY_PREFIXES.some((prefix) => ip.startsWith(prefix))) {
    return { isBot: true, botType: "apple_mpp" };
  }

  if (
    userAgent.includes("Outlook-iOS") ||
    userAgent.includes("Microsoft Outlook") ||
    userAgent.includes("ms-office")
  ) {
    return { isBot: true, botType: "outlook_prefetch" };
  }

  if (timeSinceDeliveryMs !== null && timeSinceDeliveryMs < 2000) {
    return { isBot: true, botType: "prefetch" };
  }

  if (
    userAgent.includes("Barracuda") ||
    userAgent.includes("Symantec") ||
    userAgent.includes("Proofpoint")
  ) {
    return { isBot: true, botType: "security_scanner" };
  }

  return { isBot: false, botType: null };
}
