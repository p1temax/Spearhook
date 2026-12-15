/**
 * Client-side IP/CIDR matcher for the records table. Mirrors the server's
 * exact-IP and prefix semantics so "already blocked" also covers CIDRs.
 */

export type IPBlacklistEntry = {
  ip_address?: string;
  enabled?: boolean;
};

type ParsedIP = { bits: 32 | 128; value: bigint };

function parseIPv4(value: string): ParsedIP | null {
  const parts = value.split(".");
  if (parts.length !== 4) return null;
  let result = BigInt(0);
  for (const part of parts) {
    if (!/^\d{1,3}$/.test(part)) return null;
    const octet = Number(part);
    if (octet < 0 || octet > 255) return null;
    result = (result << BigInt(8)) | BigInt(octet);
  }
  return { bits: 32, value: result };
}

function parseIPv6(value: string): ParsedIP | null {
  let input = value.toLowerCase().split("%")[0];
  if (!input.includes(":")) return null;

  // Convert an embedded IPv4 tail (::ffff:192.0.2.1) into two hex groups.
  if (input.includes(".")) {
    const lastColon = input.lastIndexOf(":");
    if (lastColon < 0) return null;
    const ipv4 = parseIPv4(input.slice(lastColon + 1));
    if (!ipv4 || ipv4.bits !== 32) return null;
    const mask = BigInt(0xffff);
    const high = Number((ipv4.value >> BigInt(16)) & mask).toString(16);
    const low = Number(ipv4.value & mask).toString(16);
    input = `${input.slice(0, lastColon + 1)}${high}:${low}`;
  }

  const halves = input.split("::");
  if (halves.length > 2) return null;
  const left = halves[0] ? halves[0].split(":") : [];
  const right = halves.length === 2 && halves[1] ? halves[1].split(":") : [];
  const explicit = left.length + right.length;
  if (halves.length === 1 && explicit !== 8) return null;
  if (halves.length === 2 && explicit > 7) return null;

  const groups = [
    ...left,
    ...Array(8 - explicit).fill("0"),
    ...right,
  ];
  if (groups.length !== 8) return null;

  let result = BigInt(0);
  for (const group of groups) {
    if (!/^[0-9a-f]{1,4}$/.test(group)) return null;
    result = (result << BigInt(16)) | BigInt(parseInt(group, 16));
  }
  return { bits: 128, value: result };
}

function parseIP(value: string): ParsedIP | null {
  const candidate = value.trim().replace(/^\[(.*)\]$/, "$1");
  if (!candidate) return null;
  return candidate.includes(":") ? parseIPv6(candidate) : parseIPv4(candidate);
}

function matchesRule(ip: ParsedIP, rule: string): boolean {
  const [addressPart, prefixPart] = rule.trim().split("/");
  const network = parseIP(addressPart);
  if (!network || network.bits !== ip.bits) return false;

  if (prefixPart === undefined) {
    return network.value === ip.value;
  }
  if (!/^\d{1,3}$/.test(prefixPart)) return false;
  const prefix = Number(prefixPart);
  if (prefix < 0 || prefix > ip.bits) return false;
  if (prefix === 0) return true;

  const shift = BigInt(ip.bits - prefix);
  return network.value >> shift === ip.value >> shift;
}

export function ipMatchesBlacklistRule(ip: string, rule: string): boolean {
  const parsed = parseIP(ip);
  if (!parsed || !rule.trim()) return false;
  return matchesRule(parsed, rule);
}

export function isIPBlacklisted(
  ip: string,
  entries: IPBlacklistEntry[],
): boolean {
  const parsed = parseIP(ip);
  if (!parsed) return false;
  return entries.some((entry) => {
    if (entry.enabled === false) return false;
    const rule = String(entry.ip_address || "").trim();
    return rule ? matchesRule(parsed, rule) : false;
  });
}
