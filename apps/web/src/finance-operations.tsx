"use client";

import { formatFinanceMinor } from "../../../packages/contracts/src/finance-money";

import FinanceStoreSubscriptionReadback from "./finance-store-subscription-readback";
import FinanceLiveEventRefundReadback from "./finance-live-event-refund-readback";
import FinanceCaptureReadback from "./finance-capture-readback";
import { useCallback, useEffect, useRef, useState } from "react";
import type { FinanceOpenDiscrepancy, FinanceOpenDiscrepancyList, FinanceDiscrepancyReadback } from "../../../packages/contracts/src/generated/apgic-v1";

type ResolutionKind = "PROVIDER_CORRECTION_CONFIRMED" | "SUPERSEDED_BY_MATCHED_RECONCILIATION" | "OPERATIONAL_EXCEPTION_ACCEPTED";
const RESOLUTION_LABELS: Record<ResolutionKind, string> = {
  PROVIDER_CORRECTION_CONFIRMED: "Исправление реестра подтверждено",
  SUPERSEDED_BY_MATCHED_RECONCILIATION: "Заменено успешной повторной сверкой",
  OPERATIONAL_EXCEPTION_ACCEPTED: "Операционное исключение принято",
};
const KIND_LABELS: Record<FinanceOpenDiscrepancy["kind"], string> = {
  PROVIDER_LEDGER_MISMATCH: "Расхождение с реестром провайдера",
  STATEMENT_MISSING: "Не найдена строка выписки",
};

function isDiscrepancy(value: unknown): value is FinanceOpenDiscrepancy {
  if (!value || typeof value !== "object") return false;
  const row = value as Partial<FinanceOpenDiscrepancy>;
  return typeof row.discrepancy_id === "string" &&
    (row.kind === "PROVIDER_LEDGER_MISMATCH" || row.kind === "STATEMENT_MISSING") &&
    typeof row.currency === "string" && /^[A-Z]{3}$/.test(row.currency) &&
    typeof row.expected_fee_minor === "number" && Number.isSafeInteger(row.expected_fee_minor) &&
    typeof row.provider_fee_minor === "number" && Number.isSafeInteger(row.provider_fee_minor) &&
    typeof row.expected_gross_minor === "number" && Number.isSafeInteger(row.expected_gross_minor) &&
    typeof row.provider_gross_minor === "number" && Number.isSafeInteger(row.provider_gross_minor) &&
    typeof row.created_at === "string" &&
    typeof row.provider_instance_id === "string" &&
    typeof row.settlement_instruction_id === "string" &&
    Array.isArray(row.evidence_refs) &&
    row.evidence_refs.every((item) => typeof item === "string");
}

const queuePageSize = 100;
const discrepancyUUID = /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;

function isList(value: unknown, after: string, expectedIdentity: string): value is FinanceOpenDiscrepancyList {
  if (!value || typeof value !== "object") return false;
  const page = value as Partial<FinanceOpenDiscrepancyList>;
  const items = page.items;
  if (!Array.isArray(items) || items.length > queuePageSize || !items.every(isDiscrepancy)) return false;
  const ids = items.map(item => item.discrepancy_id.toLowerCase());
  if (new Set(ids).size !== ids.length || (after && ids.includes(after.toLowerCase()))) return false;
  // Old servers can still return their first bounded list. Never interpret
  // an old response (or one partially claiming pagination) as a later page.
  if (page.total_open === undefined && page.next_cursor === undefined && page.operator_identity_id === undefined) {
    return after === "" && expectedIdentity === "";
  }
  return typeof page.operator_identity_id === "string" && discrepancyUUID.test(page.operator_identity_id) &&
    (!expectedIdentity || expectedIdentity === page.operator_identity_id) &&
    typeof page.total_open === "number" && Number.isSafeInteger(page.total_open) &&
    page.total_open >= items.length && typeof page.next_cursor === "string" &&
    ids.every(id => discrepancyUUID.test(id)) &&
    (page.next_cursor === "" || (items.length === queuePageSize && page.total_open > items.length &&
      discrepancyUUID.test(page.next_cursor) && page.next_cursor === items[items.length - 1].discrepancy_id)) &&
    (after !== "" || ((page.total_open > items.length) === (page.next_cursor !== "")));
}

function money(minor: number, currency: string): string {
  return formatFinanceMinor(minor, currency, "symbol");
}

export default function FinanceOperationsQueue() {
  const [items, setItems] = useState<FinanceOpenDiscrepancy[]>([]);
  const [pageAfter, setPageAfter] = useState("");
  const [nextCursor, setNextCursor] = useState("");
  const [totalOpen, setTotalOpen] = useState<number|null>(null);
  const [operatorID, setOperatorID] = useState("");
  const [state, setState] = useState<"IDLE" | "LOADING" | "READY" | "DENIED" | "ERROR">("IDLE");
  const [selectedID, setSelectedID] = useState("");
  const [kind, setKind] = useState<ResolutionKind>("PROVIDER_CORRECTION_CONFIRMED");
  const [reason, setReason] = useState("");
  const [evidenceText, setEvidenceText] = useState("");
  const [providerEvidenceID, setProviderEvidenceID] = useState("");
  const [supersedingResultID, setSupersedingResultID] = useState("");
  const [idempotencyKey, setIdempotencyKey] = useState("");
  const [outcomeUnknown, setOutcomeUnknown] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [checkingReadback, setCheckingReadback] = useState(false);
  const [resultMessage, setResultMessage] = useState("");
  const [totp, setTotp] = useState("");
  const [mfaState, setMfaState] = useState<"IDLE" | "LOADING" | "VERIFIED" | "ERROR">("IDLE");
  const inFlight = useRef(false);
  const loadEpoch = useRef(0);
  const sessionEpoch = useRef(0);
  const mounted = useRef(true);

  const refresh = useCallback(async (after = "", expectedIdentity = "") => {
    const epoch = ++loadEpoch.current;
    setState("LOADING");
    try {
      const response = await fetch("/v1/finance/operations/discrepancies?limit=" + queuePageSize +
        (after ? "&after=" + encodeURIComponent(after) : ""), {
        method: "GET",
        credentials: "include",
        cache: "no-store",
        headers: { Accept: "application/json", ...(expectedIdentity ? {"X-Finance-Identity": expectedIdentity} : {}) },
      });
      if (!mounted.current || epoch !== loadEpoch.current) return;
      if (response.status === 401 || response.status === 403) {
        setItems([]);
        setTotalOpen(null);
        setNextCursor("");
        setState("DENIED");
        return null;
      }
      if (!response.ok) throw new Error("finance operations unavailable");
      const payload: unknown = await response.json();
      if (!mounted.current || epoch !== loadEpoch.current) return;
      if (!isList(payload, after, expectedIdentity)) throw new Error("finance operations contract invalid");
      setItems(payload.items);
      setPageAfter(after);
      setTotalOpen(payload.total_open ?? null);
      setOperatorID(payload.operator_identity_id ?? "");
      setNextCursor(payload.next_cursor ?? "");
      setSelectedID(previous => payload.items.some(item => item.discrepancy_id === previous) ? previous : "");
      setState("READY");
      return payload.items;
    } catch {
      if (!mounted.current || epoch !== loadEpoch.current) return;
      setItems([]);
      setTotalOpen(null);
      setNextCursor("");
      setState("ERROR");
      return null;
    }
  }, []);

  useEffect(() => {
    mounted.current = true;
    // A replacement session may belong to another operator. Remove the
    // old private page and pending action; never carry a decision key or
    // delayed reply across that boundary. In the unchanged session,
    // ordinary read failures still preserve an uncertain action exactly.
    const changed = () => {
      sessionEpoch.current += 1;
      loadEpoch.current += 1;
      inFlight.current = false;
      setItems([]); setPageAfter(""); setNextCursor(""); setTotalOpen(null); setOperatorID("");
      setSelectedID(""); setKind("PROVIDER_CORRECTION_CONFIRMED");
      setReason(""); setEvidenceText(""); setProviderEvidenceID(""); setSupersedingResultID("");
      setIdempotencyKey(""); setOutcomeUnknown(false); setSubmitting(false); setCheckingReadback(false);
      setMfaState("IDLE"); setTotp("");
      setResultMessage("Сессия изменена. Проверьте прежнее решение из исходной сессии, если его результат был неизвестен.");
      void refresh();
    };
    void refresh();
    window.addEventListener("apgic:client-session-established", changed);
    return () => {
      mounted.current = false; loadEpoch.current += 1; sessionEpoch.current += 1;
      window.removeEventListener("apgic:client-session-established", changed);
    };
  }, [refresh]);

  const selected = items.find(item => item.discrepancy_id === selectedID);
  const evidenceRefs = evidenceText.split("\n").map(value => value.trim()).filter(Boolean);
  const valid = Boolean(selected && reason.trim().length >= 10 && evidenceRefs.length > 0 &&
    (kind !== "PROVIDER_CORRECTION_CONFIRMED" || providerEvidenceID.trim()) &&
    (kind !== "SUPERSEDED_BY_MATCHED_RECONCILIATION" || supersedingResultID.trim()));
  const invalidateKey = () => { if (!outcomeUnknown) setIdempotencyKey(""); };
  const select = (id: string) => {
    setSelectedID(id);
    setKind("PROVIDER_CORRECTION_CONFIRMED");
    setReason("");
    setEvidenceText("");
    setProviderEvidenceID("");
    setSupersedingResultID("");
    setIdempotencyKey("");
    setOutcomeUnknown(false);
    setResultMessage("");
  };
  async function verifySecondFactor() {
    if (!/^\d{6}$/.test(totp) || mfaState === "LOADING") return;
    const epoch = sessionEpoch.current;
    const current = () => mounted.current && epoch === sessionEpoch.current;
    setMfaState("LOADING");
    try {
      const response = await fetch("/v1/finance/mfa/verify", {
        method: "POST", credentials: "include", cache: "no-store",
        headers: { "Content-Type": "application/json", "X-APGIC-MFA": "totp-v1" },
        body: JSON.stringify({ code: totp }),
      });
      if (!current()) return;
      setTotp("");
      if (response.status === 204) {
        setMfaState("VERIFIED");
        setResultMessage("Второй фактор проверен сервером. Подтверждение действует не более 10 минут и только в этой сессии.");
      } else {
        setMfaState("ERROR");
        setResultMessage("Подтверждение отклонено. Проверьте код и наличие заранее выданного фактора.");
      }
    } catch {
      if (current()) {
        setMfaState("ERROR");
        setResultMessage("Не удалось связаться с сервером MFA; финансовое решение не выполнено.");
      }
    }
  }

  async function resolve() {
    if (!valid || !selected || inFlight.current) return;
    const epoch = sessionEpoch.current;
    const current = () => mounted.current && epoch === sessionEpoch.current;
    inFlight.current = true;
    setSubmitting(true);
    setResultMessage("");
    // Preserve the key after network uncertainty so retry cannot create a
    // second economic decision. Never send client-supplied operator/audit IDs.
    const key = idempotencyKey || crypto.randomUUID();
    setIdempotencyKey(key);
    try {
      const response = await fetch(
        `/v1/finance/operations/discrepancies/${encodeURIComponent(selected.discrepancy_id)}/resolutions`,
        {
          method: "POST", credentials: "include", cache: "no-store",
          headers: { "Content-Type": "application/json", Accept: "application/json", ...(operatorID ? {"X-Finance-Identity": operatorID} : {}) },
          body: JSON.stringify({
            idempotency_key: key, kind, reason: reason.trim(), evidence_refs: evidenceRefs,
            ...(kind === "PROVIDER_CORRECTION_CONFIRMED" ? { provider_evidence_id: providerEvidenceID.trim() } : {}),
            ...(kind === "SUPERSEDED_BY_MATCHED_RECONCILIATION" ? { superseding_result_id: supersedingResultID.trim() } : {}),
          }),
        },
      );
      if (!current()) return;
      if (response.ok) {
        setOutcomeUnknown(false);
        select("");
        const readbackConfirmed = (await refresh(pageAfter, operatorID)) !== null;
        if (current()) setResultMessage(readbackConfirmed
          ? "Решение записано сервером; очередь прочитана повторно."
          : "Сервер подтвердил запись решения, но повторная проверка очереди недоступна. Не отправляйте новое решение; обновите очередь позже.");
      } else {
        if (response.status >= 500) {
          // A gateway/backend failure can occur after the append committed.
          setOutcomeUnknown(true);
          setResultMessage("Сервер не подтвердил результат. Поля решения заблокированы; проверьте точный статус или повторите с тем же ключом.");
          return;
        }
        if (response.status === 428) setMfaState("IDLE");
        if (response.status === 401 || response.status === 403) {
          setState("DENIED"); setMfaState("IDLE");
        }
        setResultMessage(response.status === 428
          ? "Для действия требуется свежий второй фактор. Проверьте код TOTP ниже; решение не записано."
          : response.status === 401 || response.status === 403
            ? "Нет действующего полномочия финансового оператора."
            : response.status === 409
              ? "Конфликт решения или ключа. Обновите очередь перед новым решением."
              : "Сервер не подтвердил запись решения. Исправьте данные либо повторите с тем же ключом.");
      }
    } catch {
      if (current()) {
        setOutcomeUnknown(true);
        setResultMessage("Сетевой результат неизвестен. Поля решения заблокированы: повторите тот же запрос с тем же ключом идемпотентности или обновите очередь для проверки статуса.");
      }
    } finally {
      if (current()) { inFlight.current = false; setSubmitting(false); }
    }
  }

  async function verifyQueue() {
    if (inFlight.current) return;
    if (!outcomeUnknown) { await refresh(pageAfter, operatorID); return; }
    // Do not infer completion from an absent item in a bounded queue. The
    // exact discrepancy remains pinned with its original key and fields.
    const pendingID = selectedID;
    if (!pendingID) return;
    const epoch = sessionEpoch.current;
    const current = () => mounted.current && epoch === sessionEpoch.current;
    inFlight.current = true;
    setCheckingReadback(true);
    try {
      const response = await fetch(`/v1/finance/operations/discrepancies/${encodeURIComponent(pendingID)}`, {
        method: "GET", credentials: "include", cache: "no-store", headers: { Accept: "application/json", ...(operatorID ? {"X-Finance-Identity": operatorID} : {}) },
      });
      if (!current()) return;
      if (response.status === 401 || response.status === 403) {
        setState("DENIED");
        setResultMessage("Доступ к точной проверке запрещён. Результат решения остаётся неизвестным; ключ сохранён.");
        return;
      }
      if (!response.ok) throw new Error("exact status unavailable");
      const proof: Partial<FinanceDiscrepancyReadback> | null = await response.json();
      if (!current()) return;
      if (!proof || proof.discrepancy_id !== pendingID || (proof.state !== "OPEN" && proof.state !== "RESOLVED")) {
        throw new Error("exact status invalid");
      }
      if (proof.state === "OPEN") {
        setState("READY");
        setResultMessage("Сервер подтвердил: расхождение ещё открыто. Повторите только исходное решение с тем же ключом.");
        return;
      }
      // The exact canonical row has an append-only resolution. This doesn't
      // claim that our earlier request (rather than another operator) applied it.
      select("");
      await refresh(pageAfter, operatorID);
      if (current()) setResultMessage("Сервер подтвердил, что расхождение больше не открыто. Новое финансовое решение по нему не отправлялось.");
    } catch {
      if (current()) setResultMessage("Точный статус не подтверждён сервером. Результат решения остаётся неизвестным; ключ и поля сохранены.");
    } finally {
      if (current()) { inFlight.current = false; setCheckingReadback(false); }
    }
  }

  return (
    <main className="journey-stage" aria-label="Финансовые расхождения">
      <h1>Финансовая сверка</h1>
      {state === "READY" && <section aria-label="Дополнительное подтверждение финансового оператора">
                <h3>Подтвердить личность (MFA)</h3>
                <p>Введите одноразовый код из предварительно выданного администратором приложения-аутентификатора. Новый фактор здесь не создаётся.</p>
                <label htmlFor="finance-totp">Одноразовый код</label>
                <input id="finance-totp" type="text" inputMode="numeric" autoComplete="one-time-code"
                  maxLength={6} pattern="[0-9]{6}" value={totp} disabled={mfaState === "LOADING"}
                  onChange={event => { setTotp(event.target.value.replace(/\D/g, "").slice(0, 6)); setMfaState("IDLE"); }} />
                <button type="button" disabled={!/^\d{6}$/.test(totp) || mfaState === "LOADING"}
                  onClick={() => void verifySecondFactor()}>
                  {mfaState === "LOADING" ? "Проверяем код…" : "Подтвердить второй фактор"}
                </button>
                {mfaState === "VERIFIED" ? <p role="status">Код принят. Срок подтверждения будет повторно проверен сервером перед финансовым решением.</p> : null}
                {mfaState === "ERROR" ? <p role="alert">MFA не подтверждён.</p> : null}
              </section>}
      {state === "READY" && <FinanceCaptureReadback onStepUpRequired={()=>setMfaState("IDLE")}/>}
      {state === "READY" && <FinanceLiveEventRefundReadback onStepUpRequired={()=>setMfaState("IDLE")}/>}
      {state === "READY" && <FinanceStoreSubscriptionReadback onStepUpRequired={()=>setMfaState("IDLE")}/>}
      {state === "READY" && <VariableCostAttribution onStepUpRequired={()=>setMfaState("IDLE")}/>}
      <p>Очередь показывает только расхождения, подтверждённые серверной сверкой с платёжным провайдером. APGIC не хранит и не переводит деньги.</p>
      <button type="button" onClick={() => void verifyQueue()} disabled={state === "LOADING" || checkingReadback || submitting}>
        {state === "LOADING" || checkingReadback ? "Обновляем…" : "Обновить очередь"}
      </button>
      {state === "DENIED" ? <p role="alert">Доступ запрещён. Нужна действующая сессия финансового оператора с выданным полномочием.</p> : null}
      {state === "ERROR" ? <p role="alert">Не удалось получить очередь с сервера. Данные не считаются актуальными.</p> : null}
      {state === "ERROR" && !outcomeUnknown && <button type="button" disabled={submitting || checkingReadback} onClick={() => void refresh("", operatorID)}>Прочитать очередь с начала</button>}
      {state === "READY" && <section aria-label="Страницы финансовой очереди">
        {totalOpen !== null
          ? <p role="status">Всего открытых расхождений на момент чтения: {totalOpen}. На странице: {items.length}.</p>
          : <p role="status">Показано расхождений: {items.length}. Полный размер очереди не подтверждён сервером.</p>}
        {pageAfter && <button type="button" disabled={!!selectedID || submitting || checkingReadback || outcomeUnknown} onClick={() => void refresh("", operatorID)}>В начало очереди</button>}
        {nextCursor && <button type="button" disabled={!!selectedID || submitting || checkingReadback || outcomeUnknown} onClick={() => void refresh(nextCursor, operatorID)}>Следующая страница</button>}
        {(pageAfter || nextCursor) && selectedID && <p>Завершите или снимите выбор расхождения перед переходом на другую страницу.</p>}
      </section>}
      {state === "READY" && items.length === 0 ? <p role="status">{pageAfter && totalOpen !== 0
        ? "После выбранной позиции нет открытых расхождений. Вернитесь в начало очереди."
        : "Открытых расхождений нет."}</p> : null}
      {state === "READY" && items.length > 0 ? (
        <section aria-label="Открытые расхождения">
          {items.map((item) => (
            <article key={item.discrepancy_id} className="journey-stage" aria-label={`Расхождение ${item.discrepancy_id}`}>
              <h2>{KIND_LABELS[item.kind]}</h2>
              <p>Создано: {new Date(item.created_at).toLocaleString("ru-RU")}</p>
              <dl>
                <dt>Ожидаемая сумма</dt><dd>{money(item.expected_gross_minor, item.currency)}</dd>
                <dt>Сумма в реестре провайдера</dt><dd>{money(item.provider_gross_minor, item.currency)}</dd>
                <dt>Ожидаемая комиссия</dt><dd>{money(item.expected_fee_minor, item.currency)}</dd>
                <dt>Комиссия провайдера</dt><dd>{money(item.provider_fee_minor, item.currency)}</dd>
                <dt>Провайдер</dt><dd>{item.provider_instance_id}</dd>
                <dt>Инструкция расчёта</dt><dd>{item.settlement_instruction_id}</dd>
                <dt>Доказательства</dt><dd>{item.evidence_refs.join(", ")}</dd>
              </dl>
            </article>
          ))}
        </section>
      ) : null}
      {state === "READY" && items.length > 0 ? (
        <section aria-label="Решение по расхождению">
          <h2>Рассмотреть расхождение</h2>
          <label htmlFor="finance-select-discrepancy">Расхождение</label>
          <select id="finance-select-discrepancy" value={selectedID} disabled={submitting || outcomeUnknown}
            onChange={event => select(event.target.value)}>
            <option value="">Выберите запись из очереди</option>
            {items.map(item => <option key={item.discrepancy_id} value={item.discrepancy_id}>{item.discrepancy_id}</option>)}
          </select>
          {selected ? (
            <>
              
              <p>Инструкция: {selected.settlement_instruction_id}. Провайдер: {selected.provider_instance_id}.</p>
              <label htmlFor="finance-resolution-kind">Тип решения</label>
              <select id="finance-resolution-kind" value={kind} disabled={submitting || outcomeUnknown}
                onChange={event => { setKind(event.target.value as ResolutionKind); invalidateKey(); }}>
                {Object.entries(RESOLUTION_LABELS).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
              </select>
              <label htmlFor="finance-resolution-reason">Обоснование</label>
              <textarea id="finance-resolution-reason" value={reason} disabled={submitting || outcomeUnknown}
                onChange={event => { setReason(event.target.value); invalidateKey(); }} />
              <label htmlFor="finance-resolution-refs">Ссылки на доказательства, по одной на строку</label>
              <textarea id="finance-resolution-refs" value={evidenceText} disabled={submitting || outcomeUnknown}
                onChange={event => { setEvidenceText(event.target.value); invalidateKey(); }} />
              {kind === "PROVIDER_CORRECTION_CONFIRMED" ? (
                <>
                  <label htmlFor="finance-provider-evidence">ID нового доказательства провайдера</label>
                  <input id="finance-provider-evidence" value={providerEvidenceID} disabled={submitting || outcomeUnknown}
                    onChange={event => { setProviderEvidenceID(event.target.value); invalidateKey(); }} />
                </>
              ) : null}
              {kind === "SUPERSEDED_BY_MATCHED_RECONCILIATION" ? (
                <>
                  <label htmlFor="finance-superseding-result">ID успешной повторной сверки</label>
                  <input id="finance-superseding-result" value={supersedingResultID} disabled={submitting || outcomeUnknown}
                    onChange={event => { setSupersedingResultID(event.target.value); invalidateKey(); }} />
                </>
              ) : null}
              <button type="button" disabled={!valid || submitting || checkingReadback} onClick={() => void resolve()}>
                {submitting ? "Проверяем решение…" : "Записать решение с серверной проверкой"}
              </button>
            </>
          ) : null}
        </section>
      ) : null}
      {resultMessage ? <p role="status">{resultMessage}</p> : null}
      <p>Запись решения требует отдельного полномочия и свежего step-up. Сервер проверяет их при каждой операции; веб-форма не предоставляет обхода. Step-up выдаётся только после проверки заранее зарегистрированного TOTP-фактора, привязанного к текущей серверной сессии.</p>
    </main>
  );
}

function VariableCostAttribution({onStepUpRequired}:{onStepUpRequired:()=>void}) {
  const [ledger,setLedger]=useState(""),[order,setOrder]=useState(""),[category,setCategory]=useState("MEDIA"),[reason,setReason]=useState(""),[busy,setBusy]=useState(false),[message,setMessage]=useState("");
  const lock=useRef(false);
  async function submit() {
    if(lock.current||!ledger.trim()||!order.trim()||reason.trim().length<10)return;
    lock.current=true;setBusy(true);setMessage("");
    try {
      const response=await fetch("/v1/finance/operations/variable-costs/"+encodeURIComponent(ledger.trim()),{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Finance":"cost-v1"},body:JSON.stringify({order_id:order.trim(),category,reason:reason.trim()})});
      if(response.status===428){onStepUpRequired();setMessage("Подтвердите личность в общем блоке MFA и повторите привязку.");return;}
      setMessage(response.status===204?"Привязка подтверждена сервером. Денежная операция не создавалась.":"Привязка не подтверждена. Проверьте проводку и полномочия.");
    }catch{setMessage("Результат неизвестен. Повторите только тот же запрос; другая привязка будет отклонена.");}
    finally{setBusy(false);lock.current=false;}
  }
  return <section aria-label="Привязка переменных расходов"><h2>Привязка переменных расходов</h2><p>Только существующая подтверждённая проводка расхода. Не создаёт платёж и не подтверждает полноту расходов.</p><label>UUID проводки <input value={ledger} onChange={e=>setLedger(e.target.value)} disabled={busy}/></label><label>UUID заказа <input value={order} onChange={e=>setOrder(e.target.value)} disabled={busy}/></label><label>Категория <select value={category} onChange={e=>setCategory(e.target.value)} disabled={busy}>{["MEDIA","MESSAGING","ACQUISITION","OTHER_DIRECT"].map(c=><option key={c}>{c}</option>)}</select></label><label>Основание <input value={reason} onChange={e=>setReason(e.target.value)} maxLength={500} disabled={busy}/></label><button type="button" disabled={busy||!ledger.trim()||!order.trim()||reason.trim().length<10} onClick={()=>void submit()}>Подтвердить привязку</button>{message&&<p role="status">{message}</p>}</section>;
}
