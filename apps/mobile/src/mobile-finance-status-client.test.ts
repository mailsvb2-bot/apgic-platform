import assert from "node:assert/strict";
import test from "node:test";
import { beneficiaryAmountLabel, describeDiscrepancy, describePayout, describeRevenueAssurance, describeSettlement, payoutLabels, formatMinor, readOwnedFinanceStatus, requireOwnedFinanceStatus } from "./mobile-finance-status-client.ts";

const orderID = "00000000-0000-4000-8000-000000000450";
const status = {
  order_id: orderID, currency: "RUB", total_amount_minor: 20000,
  commission_policy_version: "commission-r2-ci-v1", platform_fee_minor: 2000, beneficiary_amount_minor: 18000,
  settlement_status: "PROVIDER_SETTLED", payout_status: "PROVIDER_PAID_OUT",
  reconciliation_outcome: "MISMATCH", discrepancy_status: "RESOLVED",
  discrepancy_resolution_kind: "PROVIDER_CORRECTION_CONFIRMED",
  disputed_amount_minor: 0, revenue_assurance: "PASS_WITH_EXCEPTION", revenue_reason_code: "R",
  execution_owner: "EXTERNAL_PROVIDER",
};
const reply = (payload: unknown, code = 200) => async () => ({ status: code, async json() { return payload; } });

test("owner readback distinguishes completed chain, exception, and known missing reconciliation", () => {
  const read = requireOwnedFinanceStatus(status, orderID);
  const completed = {...read, reconciliation_outcome: "MATCHED" as const, revenue_assurance: "PASS" as const, revenue_reason_code: "REVENUE_RECONCILED"};
  assert.equal(describeRevenueAssurance(completed), "Цепочка финансовых подтверждений и сверка подтверждены.");
  assert.equal(describeRevenueAssurance({...read, revenue_assurance:"PASS_WITH_EXCEPTION", revenue_reason_code:"REVENUE_TYPED_EXCEPTION"}), "Цепочка подтверждений собрана с зарегистрированным расхождением; это не успешная сверка.");
  assert.equal(describeRevenueAssurance({...read, reconciliation_outcome:"NOT_RECONCILED", revenue_assurance:"BLOCK", revenue_reason_code:"REVENUE_RECONCILIATION_MISSING"}), "Финансовая цепочка ещё не подтверждена сверкой.");
  assert.equal(describeDiscrepancy({...read, discrepancy_resolution_kind:"OPERATIONAL_EXCEPTION_ACCEPTED"}), "Расхождение закрыто как операционное исключение, не как успешная сверка.");
  assert.equal(describeDiscrepancy({...read, discrepancy_resolution_kind:"PROVIDER_CORRECTION_CONFIRMED"}), "Расхождение закрыто: подтверждено исправление реестра провайдера.");
  assert.equal(describeDiscrepancy({...read, discrepancy_resolution_kind:"SUPERSEDED_BY_MATCHED_RECONCILIATION"}), "Расхождение закрыто по результату повторной сверки.");
  assert.equal(describeDiscrepancy({...read, discrepancy_resolution_kind:undefined}), "Расхождение закрыто; основание пока не подтверждено.");
});

test("native finance status reads the owner-scoped provider-executed projection", async () => {
  let url = "", cookie = "", cache = "";
  const actual = await readOwnedFinanceStatus(
    { baseURL: "https://apgic.ru", sessionCookie: "__Host-apgic_session=trusted" }, orderID,
    async (u, init) => { url = u; cookie = init?.headers?.Cookie ?? ""; cache = init?.cache ?? ""; return { status: 200, async json() { return status; } }; },
  );
  assert.equal(actual.discrepancy_status, "RESOLVED");
  assert.equal(url, `https://apgic.ru/v1/finance/orders/${orderID}/status`);
  assert.equal(cookie, "__Host-apgic_session=trusted");
  assert.equal(cache, "no-store");
  assert.equal(formatMinor(18000, "RUB"), "180,00 RUB");
});

test("native finance status fails closed on foreign, custodial or inconsistent payloads", () => {
  for (const bad of [
    { ...status, order_id: "foreign" },
    { ...status, execution_owner: "APGIC" },
    { ...status, discrepancy_status: "IGNORED" },
    ...["discrepancy_status", "reconciliation_outcome", "payout_status", "settlement_status"].map(field => ({ ...status, [field]: "toString" })),
    { ...status, platform_fee_minor: 3000 },
    { ...status, commission_policy_version: { code: "v1" } },
    { ...status, payout_reason_code: { code: "PAYOUT_PROVIDER_REJECTED" } },
    { ...status, payout_reason_code: "PAYOUT_PROVIDER_REJECTED" },
    { ...status, settlement_status: "INSTRUCTED" },
    { ...status, settlement_hold_reasons: "REFUND_PENDING" },
    { ...status, settlement_hold_reasons: ["REFUND_PENDING", null] },
    { ...status, apgic_balance_minor: 18000 },
    { ...status, total_amount_minor: 1.5 },
  ]) {
    assert.throws(() => requireOwnedFinanceStatus(bad, orderID), /FINANCE_STATUS_INVALID/);
  }
});

test("the pending or held view cannot display an incomplete settlement split", async () => {
  const config = { baseURL: "https://apgic.ru" };
  const pending = {
    ...status, settlement_status: "INSTRUCTED", payout_status: "AWAITING_PROVIDER_ELIGIBILITY",
    reconciliation_outcome: "NOT_RECONCILED", discrepancy_status: "NONE",
  };
  const paused = {
    ...pending, settlement_status: "HELD", payout_status: "NOT_ELIGIBLE",
    settlement_hold_reasons: ["REFUND_PENDING"], commission_policy_version: undefined,
    platform_fee_minor: undefined, beneficiary_amount_minor: undefined,
  };
  for (const inconsistent of [
    { ...pending, platform_fee_minor: undefined },
    { ...pending, beneficiary_amount_minor: undefined },
    { ...pending, platform_fee_minor: undefined, beneficiary_amount_minor: undefined },
    { ...pending, payout_status: "NOT_ELIGIBLE" },
    { ...paused, payout_status: "AWAITING_PROVIDER_ELIGIBILITY" },
    { ...paused, platform_fee_minor: 2000, beneficiary_amount_minor: 18000 },
  ]) {
    await assert.rejects(readOwnedFinanceStatus(config, orderID, reply(inconsistent)), /FINANCE_STATUS_INVALID/);
  }
  assert.equal((await readOwnedFinanceStatus(config, orderID, reply(pending))).beneficiary_amount_minor, 18000);
  assert.equal((await readOwnedFinanceStatus(config, orderID, reply(paused))).beneficiary_amount_minor, undefined);
});

test("a paid status must carry the actual positive beneficiary amount", async () => {
  const config = { baseURL: "https://apgic.ru" };
  for (const amounts of [
    { ...status, beneficiary_amount_minor: undefined },
    { ...status, platform_fee_minor: undefined },
    { ...status, platform_fee_minor: status.total_amount_minor, beneficiary_amount_minor: 0 },
  ]) {
    await assert.rejects(readOwnedFinanceStatus(config, orderID, reply(amounts)), /FINANCE_STATUS_INVALID/);
  }
  const confirmed = await readOwnedFinanceStatus(config, orderID, reply(status));
  assert.equal(confirmed.beneficiary_amount_minor, 18000);
});

test("a bank reconciliation cannot confirm an unpaid instruction or a rejected payout", async () => {
  for (const payout of ["INSTRUCTED", "BLOCKED"] as const) {
    for (const outcome of ["MATCHED", "MISMATCH"] as const) {
      await assert.rejects(readOwnedFinanceStatus({ baseURL: "https://apgic.ru" }, orderID, reply({
        ...status, payout_status: payout, reconciliation_outcome: outcome,
      })), /FINANCE_STATUS_INVALID/);
    }
  }
  const corrected = await readOwnedFinanceStatus({ baseURL: "https://apgic.ru" }, orderID, reply({
    ...status, reconciliation_outcome: "MATCHED",
  }));
  assert.equal(corrected.payout_status, "PROVIDER_PAID_OUT");
  assert.equal(corrected.reconciliation_outcome, "MATCHED");
});

test("native specialist cannot see an instruction or bank rejection before settlement proof", async () => {
  const config = { baseURL: "https://apgic.ru" };
  const expected = {
    ...status, reconciliation_outcome: "NOT_RECONCILED", discrepancy_status: "NONE",
  };
  for (const phase of [
    { payout_status: "INSTRUCTED" },
    { payout_status: "BLOCKED", payout_reason_code: "PAYOUT_PROVIDER_REJECTED" },
    { payout_status: "BLOCKED", payout_reason_code: "PAYOUT_PROVIDER_ELIGIBILITY_REVOKED" },
  ]) {
    for (const invalid of [
      { settlement_status: "INSTRUCTED" },
      { settlement_status: "HELD" },
      { beneficiary_amount_minor: undefined },
      { platform_fee_minor: expected.total_amount_minor, beneficiary_amount_minor: 0 },
    ]) {
      await assert.rejects(readOwnedFinanceStatus(config, orderID, reply({
        ...expected, ...phase, ...invalid,
      })), /FINANCE_STATUS_INVALID/);
    }
    const afterProof = await readOwnedFinanceStatus(config, orderID, reply({ ...expected, ...phase }));
    assert.equal(afterProof.payout_status, phase.payout_status);
  }
  const waiting = await readOwnedFinanceStatus(config, orderID, reply({
    ...expected, settlement_status: "INSTRUCTED", payout_status: "AWAITING_PROVIDER_ELIGIBILITY",
  }));
  assert.match(describeSettlement(waiting), /ещё не подтвердил расчёт/);
});

test("native finance status maps session, ownership and outage to typed errors", async () => {
  for (const [code, expected] of [
    [401, /FINANCE_SESSION_REQUIRED/], [403, /FINANCE_SESSION_REQUIRED/],
    [404, /FINANCE_ORDER_NOT_FOUND/], [503, /FINANCE_STATUS_UNAVAILABLE/],
  ] as const) {
    await assert.rejects(readOwnedFinanceStatus({ baseURL: "https://apgic.ru" }, orderID, reply({}, code)), expected);
  }
  await assert.rejects(readOwnedFinanceStatus({ baseURL: "http://evil.example" }, orderID, reply(status)), /FINANCE_ORIGIN_INVALID/);
  await assert.rejects(readOwnedFinanceStatus({ baseURL: "https://apgic.ru" }, "../x", reply(status)), /FINANCE_ORDER_ID_INVALID/);
});

test("a created instruction is not an external confirmation or delivery receipt", async () => {
  const phase = await readOwnedFinanceStatus({ baseURL: "https://apgic.ru" }, orderID, reply({
    ...status, payout_status: "INSTRUCTED",
    reconciliation_outcome: "NOT_RECONCILED", discrepancy_status: "NONE",
  }));
  assert.match(describeSettlement(phase), /подтвердил расчёт/);
  assert.match(payoutLabels[phase.payout_status], /ещё не подтвердил выплату/);
});

test("the specialist sees an evidenced refund before settlement, not a balance owed", async () => {
  const phase = await readOwnedFinanceStatus({ baseURL: "https://apgic.ru" }, orderID, reply({
    ...status, settlement_status: "HELD", payout_status: "NOT_ELIGIBLE",
    settlement_hold_reasons: ["POLICY_NOT_CONFIGURED", "REFUND_PENDING", "REFUNDED_BEFORE_SETTLEMENT"],
    reconciliation_outcome: "NOT_RECONCILED", discrepancy_status: "NONE",
    platform_fee_minor: undefined, beneficiary_amount_minor: undefined,
  }));
  assert.match(describeSettlement(phase), /подтвердил возврат до расчёта/);
  assert.match(describeSettlement({ ...phase, settlement_hold_reasons: ["REFUND_PENDING"] }), /ранее ожидалось/);
  assert.match(describeSettlement({ ...phase, settlement_hold_reasons: ["NEW_REASON"] }), /причина не подтверждена/);
  assert.equal(beneficiaryAmountLabel({ payout_status: "INSTRUCTED" }), "Рассчитанная доля специалиста");
  assert.equal(beneficiaryAmountLabel({ payout_status: "BLOCKED" }), "Рассчитанная доля специалиста");
  assert.equal(beneficiaryAmountLabel({ payout_status: "PROVIDER_PAID_OUT" }), "Провайдер выплатил специалисту");
});

test("an explicit provider rejection is distinct from an unspecified block", async () => {
  const phase = await readOwnedFinanceStatus({ baseURL: "https://apgic.ru" }, orderID, reply({
    ...status, payout_status: "BLOCKED", payout_reason_code: "PAYOUT_PROVIDER_REJECTED",
    reconciliation_outcome: "NOT_RECONCILED", discrepancy_status: "NONE",
  }));
  assert.match(describePayout(phase), /отказе в выплате/);
  assert.equal(describePayout({ payout_status: "BLOCKED" }), payoutLabels.BLOCKED);
});

test("a contradictory bank final status cannot be combined with a paid or reconciled projection", async () => {
  const conflict = { ...status, payout_status: "BLOCKED", payout_reason_code: "PAYOUT_BANK_FINAL_STATUS_CONFLICT", reconciliation_outcome: "NOT_RECONCILED" };
  const validated = await readOwnedFinanceStatus({ baseURL: "https://apgic.ru" }, orderID, reply(conflict));
  assert.equal(beneficiaryAmountLabel(validated), "Рассчитанная доля специалиста");
  assert.match(describePayout(validated), /противоречивые окончательные статусы/);
  await assert.rejects(readOwnedFinanceStatus({ baseURL: "https://apgic.ru" }, orderID, reply({ ...conflict, payout_status: "PROVIDER_PAID_OUT" })), /FINANCE_STATUS_INVALID/);
  await assert.rejects(readOwnedFinanceStatus({ baseURL: "https://apgic.ru" }, orderID, reply({ ...conflict, reconciliation_outcome: "MATCHED" })), /FINANCE_STATUS_INVALID/);
});

test("the specialist sees which party can clear a blocked payout", async () => {
  const cases = [
    ["PAYOUT_PROVIDER_ELIGIBILITY_REVOKED", "Провайдер отозвал подтверждение условий выплаты. Сведений об исполнении пока нет."],
    ["PAYOUT_BANK_FINAL_STATUS_CONFLICT", "Банк сообщил противоречивые окончательные статусы выплаты. Финансовая служба должна проверить сведения."],
    ["PAYOUT_BANK_READBACK_UNVERIFIED", "Не подтверждён окончательный статус выплаты в банке. Финансовая служба должна проверить сведения."],
    ["PAYOUT_INCOMING_REFERENCE_REUSED", "Получено подтверждение входящего платежа вместо выплаты. Финансовая служба должна проверить сведения."],
    ["PAYOUT_RECEIPT_REFERENCE_CONFLICT", "Подтверждение выплаты относится к нескольким расчётам. Финансовая служба должна проверить сведения."],
    ["PAYOUT_ZERO_BENEFICIARY", "По этому расчёту нет суммы к выплате."],
    ["PAYOUT_REFUND_BLOCKED", "Выплата приостановлена: по заказу есть возврат."],
    ["PAYOUT_SETTLEMENT_EVIDENCE_MISSING", "Выплата ждёт подтверждения расчёта от провайдера."],
    ["PAYOUT_PROVIDER_CAPABILITY_MISSING", "Этот платёжный провайдер не поддерживает выплату по заказу."],
    ["PAYOUT_PROVIDER_ELIGIBILITY_NOT_CONFIRMED", "Провайдер ещё не подтвердил, что по заказу возможна выплата."],
  ] as const;
  for (const [reason, label] of cases) {
    const phase = await readOwnedFinanceStatus({ baseURL: "https://apgic.ru" }, orderID, reply({
      ...status, payout_status: "BLOCKED", payout_reason_code: reason,
      reconciliation_outcome: "NOT_RECONCILED", discrepancy_status: "NONE",
    }));
    assert.equal(describePayout(phase), label);
  }
  assert.equal(describePayout({ payout_status: "BLOCKED", payout_reason_code: "FUTURE_UNKNOWN_REASON" }),
    payoutLabels.BLOCKED);
});

test("finance status times out while the body stalls, then allows a fresh read", async t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let releaseBody: (value: unknown) => void = () => {};
  let requestSignal: AbortSignal | undefined;
  const config = { baseURL: "https://apgic.ru" };
  const pending = readOwnedFinanceStatus(config, orderID, async (_url, init) => {
    requestSignal = init?.signal;
    return { status: 200, json: () => new Promise(resolve => { releaseBody = resolve; }) };
  });
  const result = assert.rejects(pending, /FINANCE_STATUS_TIMEOUT/);
  await Promise.resolve();
  t.mock.timers.tick(7999);
  assert.equal(requestSignal?.aborted, false);
  t.mock.timers.tick(1);
  await result;
  assert.equal(requestSignal?.aborted, true);
  releaseBody(status);
  const retry = await readOwnedFinanceStatus(config, orderID, reply(status));
  assert.equal(retry.payout_status, "PROVIDER_PAID_OUT");
});

test("switching orders aborts the old status read even if its body is still pending", async () => {
  const account = new AbortController();
  const config = { baseURL: "https://apgic.ru", signal: account.signal };
  let releaseBody: (value: unknown) => void = () => {};
  let signal: AbortSignal | undefined;
  const old = readOwnedFinanceStatus(config, orderID, async (_url, init) => {
    signal = init?.signal;
    return { status: 200, json: () => new Promise(resolve => { releaseBody = resolve; }) };
  });
  const cancelled = assert.rejects(old, /FINANCE_STATUS_CANCELLED/);
  await Promise.resolve();
  account.abort();
  releaseBody(status);
  await cancelled;
  assert.equal(signal?.aborted, true);
  let anotherRequest = false;
  await assert.rejects(readOwnedFinanceStatus(config, orderID, async () => {
    anotherRequest = true;
    return reply(status)();
  }), /FINANCE_STATUS_CANCELLED/);
  assert.equal(anotherRequest, false);
  assert.equal((await readOwnedFinanceStatus({ baseURL: config.baseURL }, orderID, reply(status))).payout_status, "PROVIDER_PAID_OUT");
});

test("finance presentation conserves minor units for zero-, two- and three-decimal currencies", () => {
  assert.equal(formatMinor(321, "JPY"), "321 JPY");
  assert.equal(formatMinor(4690, "KWD"), "4,690 KWD");
  assert.equal(formatMinor(123, "RUB"), "1,23 RUB");
});

test("bank acceptance is never labelled as a completed payout", async () => {
  const phase = { ...status, payout_status: "INSTRUCTED", payout_reason_code: "PAYOUT_BANK_READBACK_PENDING", reconciliation_outcome: "NOT_RECONCILED" };
  const observed = await readOwnedFinanceStatus({ baseURL: "https://apgic.ru" }, orderID, reply(phase));
  assert.equal(describePayout(observed), "Банк принял запрос на выплату. Исполнение ещё не подтверждено.");
  assert.equal(beneficiaryAmountLabel(observed), "Рассчитанная доля специалиста");
  await assert.rejects(readOwnedFinanceStatus({ baseURL: "https://apgic.ru" }, orderID, reply({ ...phase, payout_status: "PROVIDER_PAID_OUT" })), /FINANCE_STATUS_INVALID/);
});
