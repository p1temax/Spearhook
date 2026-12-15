import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { ipMatchesBlacklistRule, isIPBlacklisted } from "./ipBlacklist";

describe("ipMatchesBlacklistRule", () => {
  it("matches exact IPv4 addresses", () => {
    assert.equal(ipMatchesBlacklistRule("203.0.113.10", "203.0.113.10"), true);
    assert.equal(ipMatchesBlacklistRule("203.0.113.11", "203.0.113.10"), false);
  });

  it("matches IPv4 CIDR ranges", () => {
    assert.equal(ipMatchesBlacklistRule("192.0.2.42", "192.0.2.0/24"), true);
    assert.equal(ipMatchesBlacklistRule("192.0.3.42", "192.0.2.0/24"), false);
    assert.equal(ipMatchesBlacklistRule("198.51.100.7", "198.51.100.0/24"), true);
  });

  it("matches IPv6 addresses and CIDRs", () => {
    assert.equal(ipMatchesBlacklistRule("2001:db8::1", "2001:db8::1"), true);
    assert.equal(ipMatchesBlacklistRule("2001:db8::2", "2001:db8::1"), false);
    assert.equal(ipMatchesBlacklistRule("2001:db8::abcd", "2001:db8::/32"), true);
    assert.equal(ipMatchesBlacklistRule("2001:db9::1", "2001:db8::/32"), false);
  });

  it("handles embedded IPv4 in IPv6 rules", () => {
    assert.equal(
      ipMatchesBlacklistRule("::ffff:192.0.2.1", "::ffff:192.0.2.0/120"),
      true,
    );
  });

  it("rejects malformed input", () => {
    assert.equal(ipMatchesBlacklistRule("not-an-ip", "203.0.113.0/24"), false);
    assert.equal(ipMatchesBlacklistRule("203.0.113.1", "203.0.113.0/99"), false);
  });
});

describe("isIPBlacklisted", () => {
  it("matches exact and CIDR entries", () => {
    const entries = [
      { ip_address: "203.0.113.10", enabled: true },
      { ip_address: "192.0.2.0/24", enabled: true },
    ];
    assert.equal(isIPBlacklisted("203.0.113.10", entries), true);
    assert.equal(isIPBlacklisted("192.0.2.99", entries), true);
    assert.equal(isIPBlacklisted("198.51.100.1", entries), false);
  });

  it("ignores disabled entries", () => {
    assert.equal(
      isIPBlacklisted("203.0.113.10", [
        { ip_address: "203.0.113.10", enabled: false },
      ]),
      false,
    );
  });
});
