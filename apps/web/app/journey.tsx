"use client";

import {exactHoldSelection,confirmExactHold,ExactHoldUnconfirmed,type ExactHoldSelection} from "../../../packages/contracts/src/exact-slot-hold";
import ReservationWithdrawalPanel from "../src/reservation-withdrawal";
import { FormEvent, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import ResumeBooking from "../src/resume-booking";
import { JoinSpecificWaitlist } from "../src/client-waitlist";
import ConsultationResultView from "../src/consultation-result";
import {growthTopics} from "../src/growth-client";
import {requireOwnedOrderForBooking} from "../../../packages/contracts/src/booking-status";
import {isResumableConsultationOrder,matchesConsultationResumeOption,matchesConsultationCheckoutResult} from "../../../packages/contracts/src/consultation-checkout-resume";
import type { OrderStatus } from "../../../packages/contracts/src/generated/apgic-v1";

type Intent = {
  id: string;
  client_identity_id: string;
  free_text: string;
  topics: string[];
  goals: string[];
  status: string;
  notice: string;
  diagnosis_asserted: boolean;
  catalog_mode: string;
};

type MatchCard = {
  offer_id?: string;
  specialist_id: string;
  display_name: string;
  profession: string;
  price_minor: number;
  currency: string;
  format: string;
  sponsored: boolean;
};

type Slot = {
  id: string;
  starts_at: string;
  ends_at: string;
  exclusive: boolean;
};

type Hold = {
  id: string;
  booking_id: string;
  state: string;
  booking_state: string;
  expires_at: string;
  reason_code: string;
};

type CheckoutOption = {
  resume_created?: boolean;
  resume_order_id?: string;
  method_code: string;
  amount_minor: number;
  currency: string;
  payment_recipient_id: string;
  execution_owner: string;
  apgic_accepts_funds: boolean;
};

type CheckoutInstruction = {
  payment_url?: string;
  hold_id: string;
  booking_id: string;
  order_id: string;
  booking_state: string;
  provider_id: string;
  method_code: string;
  amount_minor: number;
  currency: string;
  payment_recipient_id: string;
  execution_owner: string;
  apgic_accepts_funds: boolean;
  notice: string;
};

type PaymentEvidence = {
  booking_id: string;
  booking_state: string;
  ledger_entry_id: string;
  credit_account_ref: string;
  apgic_accepts_funds: boolean;
  idempotent: boolean;
  notice: string;
};

type Cancellation = {
  booking_state: string;
  refund_state: string;
  provider_id: string;
  execution_owner: string;
  original_ledger_id: string;
  reversal_ledger_id: string;
  apgic_accepts_funds: boolean;
  apgic_returns_funds: boolean;
  idempotent: boolean;
  notice: string;
};

const METHOD_LABELS: Record<string, string> = {
  BANK_CARD: "Карта через внешнего провайдера",
  SBP: "СБП через внешнего провайдера",
};

const TOPICS = [
  { id: "anxiety", label: "Тревога и волнение" },
  { id: "sleep", label: "Сон" },
  { id: "career", label: "Карьера и работа" },
  { id: "relationships", label: "Отношения" },
] as const;

const QUICK_STARTS = [
  { label: "Тревога и стресс", example: "Мне тревожно перед выступлениями" },
  { label: "Проблемы со сном", example: "Мне сложно засыпать и восстанавливаться после рабочего дня. Хочу улучшить сон." },
  { label: "Отношения", example: "Мне непросто выстраивать отношения и договариваться с близкими. Хочу обсудить ситуацию." },
  { label: "Работа и карьера", example: "Не понимаю, куда двигаться в работе. Хочу разобраться в карьерных целях." },
] as const;

const PROFESSIONS: Record<string, string> = {
  PSYCHOLOGIST: "Психолог",
  CAREER_COACH: "Карьерный консультант",
};

function clientUUID() {
  const value = new Uint8Array(16);
  globalThis.crypto.getRandomValues(value);
  value[6] = (value[6] & 0x0f) | 0x40;
  value[8] = (value[8] & 0x3f) | 0x80;
  const hex = Array.from(value, (byte) => byte.toString(16).padStart(2, "0")).join("");
  return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join("-");
}

async function postJSON<T>(path: string, body: unknown): Promise<T> {
  const response = await fetch(path, {
    method: "POST",
    headers: { "content-type": "application/json", "x-correlation-id": clientUUID() },
    body: JSON.stringify(body),
  });
  const payload = await response.json();
  if (!response.ok) {
    throw new Error(payload.message_safe || "Не удалось выполнить запрос.");
  }
  return payload as T;
}

function money(minor: number, currency: string) {
  const amount = new Intl.NumberFormat("ru-RU").format(minor / 100);
  return currency === "RUB" ? `${amount} ₽` : `${amount} ${currency}`;
}

function when(value: string) {
  return new Intl.DateTimeFormat("ru-RU", {
    weekday: "short",
    day: "numeric",
    month: "long",
    hour: "2-digit",
    minute: "2-digit",
  }).format(new Date(value));
}

function initials(name: string) {
  return name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((part) => part[0]?.toUpperCase() ?? "")
    .join("");
}

const JOURNEY_STEPS = [
  { id: 1, label: "Запрос", hint: "Расскажите, что происходит" },
  { id: 2, label: "Подбор", hint: "Сравните специалистов" },
  { id: 3, label: "Время", hint: "Выберите удобный слот" },
  { id: 4, label: "Оплата", hint: "Оплатите у провайдера" },
  { id: 5, label: "Консультация", hint: "Подключитесь в назначенное время" },
] as const;

export function Journey() {
  const [text, setText] = useState("");
  useEffect(()=>{
    const topic=new URLSearchParams(window.location.search).get("topic")||"";
    if(Object.hasOwn(growthTopics,topic))setText(current=>current||growthTopics[topic]);
  },[]);
  const [intent, setIntent] = useState<Intent | null>(null);
  const [topics, setTopics] = useState<string[]>([]);
  const [matches, setMatches] = useState<MatchCard[] | null>(null);
  // A catalog preference is presentation-only and NEVER bypasses confirmed
  // HelpIntent, qualification, ranking, price, ownership, or availability.
  const [requestedSpecialistID, setRequestedSpecialistID] = useState("");
  const [requestedOfferID, setRequestedOfferID] = useState("");
  useEffect(() => {
    const ref = new URLSearchParams(window.location.search).get("specialist_id") ?? "";
    if (/^[a-f0-9-]{36}$/i.test(ref)) setRequestedSpecialistID(ref);
    const offer = new URLSearchParams(window.location.search).get("offer_id") ?? "";
    if (/^[a-f0-9-]{36}$/i.test(offer)) setRequestedOfferID(offer);
  }, []);
  const [search, setSearch] = useState<{ notice: string; stale: boolean; rebuilt: boolean; owns_qualification: boolean; entries: { specialist_id: string; display_name: string }[] } | null>(null);
  // A reviewed specialist may be publicly published before an actual priced
  // consultation and bookable slot exists. These are discovery-only profiles,
  // never actionable MatchCards; don't invent a price or a booking control.
  const livePreview = intent?.catalog_mode === "LIVE" && matches !== null
    ? search?.entries ?? []
    : [];
  const [specialist, setSpecialist] = useState<MatchCard | null>(null);
  const [slots, setSlots] = useState<Slot[]>([]);
  const [slotAvailability, setSlotAvailability] = useState<"IDLE" | "CHECKING" | "AVAILABLE" | "EMPTY" | "UNAVAILABLE">("IDLE");
  // Every selection has its own version. A delayed HTTP response must never
  // replace a newer specialist or resurrect another client's checkout UI.
  const selectedAvailabilityRequest = useRef(0);
  const [hold, setHold] = useState<Hold | null>(null);
  const [pendingExactHold,setPendingExactHold]=useState<ExactHoldSelection|null>(null);
  const [heldSlotID, setHeldSlotID] = useState("");
  const [acquiringSlotID, setAcquiringSlotID] = useState("");
  const [restoredHold, setRestoredHold] = useState<Hold | null>(null);
  const [restoration, setRestoration] = useState<"CHECKING" | "READY" | "DENIED" | "UNAVAILABLE">("CHECKING");
  const [resumeTarget, setResumeTarget] = useState<HTMLElement | null>(null);
  const [resumeRequested, setResumeRequested] = useState(false);
  useEffect(() => { setResumeTarget(document.getElementById("resume-booking-slot")); }, []);
  useEffect(() => {
    let active = true;
    const requestVersion = selectedAvailabilityRequest.current;
    const url = new URL(window.location.href);
    const handoff = url.searchParams.get("resume_hold");
    if (handoff !== null) {
      url.searchParams.delete("resume_hold");
      window.history.replaceState(window.history.state, "", url.pathname + url.search + url.hash);
      if (/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(handoff)) {
        sessionStorage.setItem("apgic:current-hold-id", handoff);
      }
    }
    const id = sessionStorage.getItem("apgic:current-hold-id");
    setResumeRequested(Boolean(id));
    if (!id) {
      setRestoration("READY");
      return () => { active = false; };
    }
    void fetch(`/v1/slot-holds/${encodeURIComponent(id)}`, { cache: "no-store", credentials: "include" })
      .then(async (response) => {
        if (response.status === 401 || response.status === 403 || response.status === 404) {
          if (active && requestVersion === selectedAvailabilityRequest.current &&
              sessionStorage.getItem("apgic:current-hold-id") === id) {
            sessionStorage.removeItem("apgic:current-hold-id");
            setRestoration("DENIED");
          }
          return;
        }
        if (!response.ok) throw new Error("Booking status unavailable");
        const value = await response.json() as Hold;
        if (value.id !== id || !value.booking_id || !value.booking_state || !value.expires_at) {
          throw new Error("Invalid booking status");
        }
        if (active && requestVersion === selectedAvailabilityRequest.current &&
            sessionStorage.getItem("apgic:current-hold-id") === id) {
          setRestoredHold(value);
          setRestoration("READY");
        }
      })
      .catch(() => {
        if (active && requestVersion === selectedAvailabilityRequest.current &&
            sessionStorage.getItem("apgic:current-hold-id") === id) {
          setRestoration("UNAVAILABLE");
        }
      });
    return () => { active = false; };
  }, []);
  async function refreshPreviousHold() {
    const requestVersion = selectedAvailabilityRequest.current;
    const id = sessionStorage.getItem("apgic:current-hold-id");
    if (!id) {
      setRestoredHold(null);
      setRestoration("DENIED");
      return;
    }
    setRestoredHold(null);
    setRestoration("CHECKING");
    try {
      const response = await fetch(`/v1/slot-holds/${encodeURIComponent(id)}`, { cache: "no-store", credentials: "include" });
      if (response.status === 401 || response.status === 403 || response.status === 404) {
        if (requestVersion === selectedAvailabilityRequest.current &&
            sessionStorage.getItem("apgic:current-hold-id") === id) {
          sessionStorage.removeItem("apgic:current-hold-id");
          setRestoration("DENIED");
        }
        return;
      }
      if (!response.ok) throw new Error("Hold status unavailable");
      const value = await response.json() as Hold;
      if (requestVersion !== selectedAvailabilityRequest.current ||
          sessionStorage.getItem("apgic:current-hold-id") !== id) return;
      if (value.id !== id || !value.booking_id || !value.booking_state || !value.expires_at) {
        throw new Error("Invalid hold status");
      }
      setRestoredHold(value);
      setRestoration("READY");
    } catch {
      if (requestVersion === selectedAvailabilityRequest.current &&
          sessionStorage.getItem("apgic:current-hold-id") === id) setRestoration("UNAVAILABLE");
    }
  }
  const [checkingActiveHold, setCheckingActiveHold] = useState(false);
  const [activeHoldUnverified, setActiveHoldUnverified] = useState(false);
  async function readCheckoutChoices(fresh:Hold,version:number){
    setOptions([]);
    setOrderStatus(null);
    let verified:OrderStatus|null=null;
    if(fresh.booking_state==="PENDING_PAYMENT"){
      const existing=await fetch(`/v1/bookings/${encodeURIComponent(fresh.booking_id)}/order`,{cache:"no-store",credentials:"include"});
      if(!existing.ok)throw new Error("Не удалось проверить ранее созданный заказ.");
      verified=requireOwnedOrderForBooking(await existing.json(),fresh.booking_id);
      if(version!==selectedAvailabilityRequest.current)return;
      setOrderStatus(verified);
      if(!isResumableConsultationOrder(fresh,verified))return;
    }else if(fresh.booking_state!=="HELD")return;
    const listed=await fetch(`/v1/slot-holds/${encodeURIComponent(fresh.id)}/checkout-options`,{cache:"no-store",credentials:"include"});
    const payload=await listed.json();
    if(version!==selectedAvailabilityRequest.current)return;
    if(!listed.ok||payload.hold_id!==fresh.id||!Array.isArray(payload.options))throw new Error("Способы оплаты недоступны.");
    setOptions(fresh.booking_state==="PENDING_PAYMENT"?payload.options.filter((option:CheckoutOption)=>matchesConsultationResumeOption(fresh,verified,option)):payload.options.filter((option:CheckoutOption)=>option.resume_created!==true));
  }
  async function refreshActiveHold() {
    if (!hold || checkingActiveHold) return;
    const requestVersion = selectedAvailabilityRequest.current;
    const holdID = hold.id;
    setCheckingActiveHold(true);
    setError("");
    try {
      const response = await fetch(`/v1/slot-holds/${encodeURIComponent(hold.id)}`, { credentials: "include", cache: "no-store" });
      if (!response.ok) throw new Error("Не удалось проверить статус брони. Повторите попытку.");
      const fresh = await response.json() as Hold;
      // Switching a specialist/slot or changing the help intent revokes
      // this response's authority to update the visible booking.
      if (requestVersion !== selectedAvailabilityRequest.current) return;
      if (fresh.id !== holdID || fresh.booking_id !== hold.booking_id ||
          !fresh.booking_state || !fresh.expires_at) throw new Error("Сервер вернул несогласованное состояние брони.");
      setHold(fresh);
      setActiveHoldUnverified(false);
      if (!conformanceProviderEvents && ["HELD","PENDING_PAYMENT"].includes(fresh.booking_state)) {
        // Payment availability has a separate owner. A failed checkout/order
        // projection must not revoke the already verified appointment read.
        try {
          await readCheckoutChoices(fresh,requestVersion);
        } catch (cause) {
          if (requestVersion !== selectedAvailabilityRequest.current) return;
          setOptions([]);
          setError(cause instanceof Error ? cause.message : "Сведения об оплате недоступны.");
        }
      }
      if (fresh.booking_state !== "HELD" && fresh.booking_state !== "PENDING_PAYMENT") {
        setInstruction(null);
        setOrderStatus(null);
        setOptions([]);
      }
    } catch (cause) {
      if (requestVersion !== selectedAvailabilityRequest.current) return;
      setActiveHoldUnverified(true);
      setOptions([]);
      setError(cause instanceof Error ? cause.message : "Статус брони недоступен.");
    } finally {
      if (requestVersion === selectedAvailabilityRequest.current) setCheckingActiveHold(false);
    }
  }
  const [holdTimeExpired, setHoldTimeExpired] = useState(false);
  useEffect(() => {
    if (!hold) {
      setHoldTimeExpired(false);
      return;
    }
    const updateExpiry = () => setHoldTimeExpired(Date.now() >= Date.parse(hold.expires_at));
    updateExpiry();
    const interval = setInterval(updateExpiry, 1000);
    return () => clearInterval(interval);
  }, [hold]);
  const [options, setOptions] = useState<CheckoutOption[]>([]);
  const [instruction, setInstruction] = useState<CheckoutInstruction | null>(null);
  const [evidence, setEvidence] = useState<PaymentEvidence | null>(null);
  const [cancellation, setCancellation] = useState<Cancellation | null>(null);
  const [orderStatus, setOrderStatus] = useState<OrderStatus | null>(null);
  const [checkingOrderStatus, setCheckingOrderStatus] = useState(false);
  const [fulfillment, setFulfillment] = useState<{ notice: string; join: string } | null>(null);
  const [session, setSession] = useState<{
    state: string;
    notice: string;
    evidence_ref?: string;
    charged_again: boolean;
    raw_content_stored?: boolean;
    refund_path_opened?: boolean;
    apgic_returns_funds?: boolean;
  } | null>(null);
  const [conformanceProviderEvents, setConformanceProviderEvents] = useState(false);
  useEffect(() => {
    let active = true;
    fetch("/v1/meta", { cache: "no-store" })
      .then((response) => response.ok ? response.json() : Promise.reject(new Error("meta unavailable")))
      .then((meta: { conformance_provider_events?: boolean }) => {
        if (active) setConformanceProviderEvents(meta.conformance_provider_events === true);
      })
      .catch(() => {
        if (active) setConformanceProviderEvents(false);
      });
    return () => { active = false; };
  }, []);
  const [providerEventID] = useState(() => clientUUID());
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  useEffect(()=>{
    const revoke=()=>{++selectedAvailabilityRequest.current;setPendingExactHold(null);setOptions([]);setInstruction(null);setOrderStatus(null);setHold(null);setRestoredHold(null);setActiveHoldUnverified(true);setCheckingActiveHold(false);setCheckingOrderStatus(false);setPending(false);};
    window.addEventListener("apgic:client-session-established",revoke);
    window.addEventListener("pagehide",revoke);
    return ()=>{++selectedAvailabilityRequest.current;window.removeEventListener("apgic:client-session-established",revoke);window.removeEventListener("pagehide",revoke);};
  },[]);

  async function interpret(event: FormEvent) {
    event.preventDefault();
    // Starting a different journey invalidates even an in-flight availability
    // HTTP response; the previous specialist may not be made bookable later.
    ++selectedAvailabilityRequest.current;
    setSlotAvailability("IDLE");
    setCheckingActiveHold(false);
    setCheckingOrderStatus(false);
    setActiveHoldUnverified(false);
    setError("");
    setPending(true);
    sessionStorage.removeItem("apgic:current-hold-id");
    setRestoredHold(null);
    // A new request invalidates the whole previous booking journey, even if
    // interpreting the replacement request fails.
    setIntent(null);
    setPendingExactHold(null);
    setTopics([]);
    setMatches(null);
    setSearch(null);
    setSpecialist(null);
    setSlots([]);
    setHold(null);
    setHeldSlotID("");
    setAcquiringSlotID("");
    setOptions([]);
    setInstruction(null);
    setOrderStatus(null);
    setEvidence(null);
    setCancellation(null);
    setFulfillment(null);
    setSession(null);
    try {
      const created = await postJSON<Intent>("/v1/help-intents", { free_text: text });
      setIntent(created);
      setTopics(created.topics);
      // Signed session was issued by server; refresh private navigation.
      window.dispatchEvent(new Event("apgic:client-session-established"));
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Не удалось разобрать запрос.");
    } finally {
      setPending(false);
    }
  }

  function toggleTopic(id: string) {
    setTopics((current) => current.includes(id) ? current.filter((item) => item !== id) : [...current, id]);
  }

  async function confirm(event: FormEvent) {
    event.preventDefault();
    if (!intent||pendingExactHold) return;
    ++selectedAvailabilityRequest.current;
    setSlotAvailability("IDLE");
    setCheckingActiveHold(false);
    setCheckingOrderStatus(false);
    setActiveHoldUnverified(false);
    sessionStorage.removeItem("apgic:current-hold-id");
    setError("");
    setPending(true);
    // Never leave matches from the previous confirmation actionable while
    // the changed topics are being confirmed, or after a failed confirmation.
    setMatches(null);
    setSearch(null);
    setSpecialist(null);
    setSlots([]);
    setHold(null);
    setHeldSlotID("");
    setAcquiringSlotID("");
    setOptions([]);
    setInstruction(null);
    setOrderStatus(null);
    setEvidence(null);
    setCancellation(null);
    setFulfillment(null);
    setSession(null);
    try {
      const confirmed = await postJSON<Intent>(`/v1/help-intents/${intent.id}/confirm`, { topics });
      setIntent(confirmed);
      const listed = await fetch(`/v1/help-intents/${confirmed.id}/matches`).then(async (response) => {
        const payload = await response.json();
        if (!response.ok) throw new Error(payload.message_safe || "Подбор недоступен.");
        return payload as { matches: MatchCard[] };
      });
      setMatches(listed.matches);
      // Live discovery follows *all* topics confirmed by the backend.
      // Qualification remains owned by the canonical specialist store;
      // this projection never makes an unpriced profile bookable.
      // Keep isolated conformance proof tools scoped to their first topic.
      const searchTopics = confirmed.catalog_mode === "LIVE"
        ? [...new Set(confirmed.topics)]
        : confirmed.topics.slice(0, 1);
      const projections = await Promise.all(searchTopics.map(async (topic) => {
        const response = await fetch(`/v1/search?topic=${encodeURIComponent(topic)}`);
        const projection = await response.json() as NonNullable<typeof search> & { message_safe?: string };
        if (!response.ok) throw new Error(projection.message_safe || "Поиск недоступен.");
        if (projection.owns_qualification) throw new Error("Поиск не должен владеть допуском.");
        return projection;
      }));
      if (projections.length > 0) {
        const first = projections[0];
        const unique = new Map<string, typeof first.entries[number]>();
        for (const projection of projections) {
          for (const entry of projection.entries) {
            unique.set(entry.specialist_id, entry);
          }
        }
        setSearch({ ...first, entries: [...unique.values()] });
      }
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Не удалось подтвердить запрос.");
    } finally {
      setPending(false);
    }
  }

  async function staleSearch() {
    const topic = topics[0];
    if (!topic) return;
    setError("");
    setPending(true);
    try {
      const view = await postJSON<{ owns_qualification: boolean; stale: boolean; entries: { specialist_id: string; display_name: string }[]; notice: string; rebuilt: boolean }>("/v1/search/stale", {
        topic,
        specialist_id: "spec-lebedeva",
      });
      if (view.owns_qualification) throw new Error("Поиск не должен владеть допуском.");
      setSearch(view);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Индекс не сброшен.");
    } finally {
      setPending(false);
    }
  }

  async function rebuildSearch() {
    const topic = topics[0];
    if (!topic) return;
    setError("");
    setPending(true);
    try {
      const view = await postJSON<{ owns_qualification: boolean; stale: boolean; rebuilt: boolean; entries: { specialist_id: string; display_name: string }[]; notice: string }>("/v1/search/rebuild", { topic });
      if (view.owns_qualification || view.stale || !view.rebuilt) throw new Error("Проекция не восстановлена из каталога.");
      setSearch(view);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Поиск не восстановлен.");
    } finally {
      setPending(false);
    }
  }

  async function choose(card: MatchCard) {
    if(pendingExactHold)return;
    const requestVersion = ++selectedAvailabilityRequest.current;
    setError("");
    setSlotAvailability("CHECKING");
    setCheckingActiveHold(false);
    setCheckingOrderStatus(false);
    setActiveHoldUnverified(false);
    sessionStorage.removeItem("apgic:current-hold-id");
    // Always discard stale booking and payment data before loading a different
    // provider's availability. A failed fetch cannot leave old checkout actions.
    setSpecialist(null);
    setSlots([]);
    setHold(null);
    setHeldSlotID("");
    setAcquiringSlotID("");
    setOptions([]);
    setInstruction(null);
    setOrderStatus(null);
    setEvidence(null);
    setCancellation(null);
    setFulfillment(null);
    setSession(null);
    try {
      const endpoint = `/v1/specialists/${encodeURIComponent(card.specialist_id)}/slots` +
        (card.offer_id ? `?offer_id=${encodeURIComponent(card.offer_id)}` : "");
      const response = await fetch(endpoint, { cache: "no-store", credentials: "include" });
      const payload: unknown = await response.json();
      if (!response.ok) {
        const message = payload && typeof payload === "object" &&
          "message_safe" in payload && typeof payload.message_safe === "string"
          ? payload.message_safe : "Расписание временно недоступно.";
        throw new Error(message);
      }
      if (!payload || typeof payload !== "object" ||
          !("specialist_id" in payload) || payload.specialist_id !== card.specialist_id ||
          !("slots" in payload) || !Array.isArray(payload.slots)) {
        throw new Error("Не удалось подтвердить актуальное расписание специалиста.");
      }
      const listed = payload.slots as unknown[];
      if (!listed.every((item) =>
        item !== null && typeof item === "object" &&
        "id" in item && typeof item.id === "string" && item.id.length > 0 &&
        "starts_at" in item && typeof item.starts_at === "string" && Number.isFinite(Date.parse(item.starts_at)) &&
        "ends_at" in item && typeof item.ends_at === "string" && Number.isFinite(Date.parse(item.ends_at)) &&
        Date.parse(item.ends_at as string) > Date.parse(item.starts_at as string) &&
        "exclusive" in item && item.exclusive === true)) {
        throw new Error("Сервер вернул некорректные данные о времени записи.");
      }
      if (requestVersion !== selectedAvailabilityRequest.current) return;
      setSpecialist(card);
      setSlots(listed as Slot[]);
      setSlotAvailability(listed.length ? "AVAILABLE" : "EMPTY");
    } catch (cause) {
      if (requestVersion !== selectedAvailabilityRequest.current) return;
      setSpecialist(card);
      setSlots([]);
      setSlotAvailability("UNAVAILABLE");
      setError(cause instanceof Error ? cause.message : "Расписание недоступно.");
    }
  }

  async function acquire(slot?: Slot) {
    // Never create a hold from a stale or unverified specialist slot card.
    const previous=pendingExactHold;
    if(pending||acquiringSlotID||!intent||(!previous&&(!slot||slotAvailability!=="AVAILABLE"||!slots.some(item=>item.id===slot.id))))return;
    if(previous&&(previous.owner!==intent.client_identity_id||previous.intent!==intent.id))return;
    const slotID=previous?.slot??slot!.id;
    // Invalidate all in-flight reads associated with a previous booking
    // even when the selected specialist did not change.
    const requestVersion = ++selectedAvailabilityRequest.current;
    setCheckingActiveHold(false);
    setCheckingOrderStatus(false);
    setActiveHoldUnverified(false);
    setError("");
    setAcquiringSlotID(slotID);
    setPending(true);
    sessionStorage.removeItem("apgic:current-hold-id");
    setRestoredHold(null);
    // A new slot attempt must not leave the previous payment instruction
    // or confirmed booking visible after an unsuccessful hold.
    setHold(null);
    setHeldSlotID("");
    setOptions([]);
    setInstruction(null);
    setOrderStatus(null);
    setEvidence(null);
    setCancellation(null);
    setFulfillment(null);
    setSession(null);
    try {
      let created:Hold;
      if(intent.catalog_mode==="LIVE"){
        const selection=previous??exactHoldSelection(intent.client_identity_id,intent.id,slotID,specialist?.offer_id??"");
        setPendingExactHold(selection);
        created=await confirmExactHold(selection,async(path,body,headers)=>{
          const response=await fetch(path,{method:body===undefined?"GET":"POST",headers:{"Content-Type":"application/json",...headers},body:body===undefined?undefined:JSON.stringify(body),credentials:"include",cache:"no-store",redirect:"error",signal:AbortSignal.timeout(15000)});
          if(!response.ok)throw Object.assign(Error("Не удалось подтвердить резерв."),{status:response.status});
          return response.json();
        },()=>requestVersion===selectedAvailabilityRequest.current&&document.visibilityState==="visible",previous!==null);
        if(requestVersion===selectedAvailabilityRequest.current)setPendingExactHold(null);
      }else created=await postJSON<Hold>("/v1/slot-holds",{help_intent_id:intent.id,slot_id:slotID});
      if (requestVersion !== selectedAvailabilityRequest.current) return;
      if (!created.id || !created.booking_id || !["HELD", "PENDING_PAYMENT", "CONFIRMED"].includes(created.booking_state) || !Number.isFinite(Date.parse(created.expires_at))) {
        throw new Error("Сервер не подтвердил удержание слота.");
      }
      sessionStorage.setItem("apgic:current-hold-id", created.id);
      setRestoredHold(null);
      setHold(created);
      setHeldSlotID(slotID);
      setActiveHoldUnverified(false);
      setInstruction(null);
      setOrderStatus(null);
      if(!conformanceProviderEvents)await readCheckoutChoices(created,requestVersion);
      else {
        const listed = await fetch(`/v1/slot-holds/${created.id}/checkout-options`, {cache: "no-store", credentials: "include"});
        const payload = await listed.json();
        if (requestVersion !== selectedAvailabilityRequest.current) return;
        if (!listed.ok) throw new Error(payload.message_safe || "Способы оплаты недоступны.");
        setOptions(payload.options);
      }
    } catch (cause) {
      if(requestVersion===selectedAvailabilityRequest.current){if(!(cause instanceof ExactHoldUnconfirmed))setPendingExactHold(null);setError(cause instanceof Error?cause.message:"Слот не удержан.");}
    } finally {
      if (requestVersion === selectedAvailabilityRequest.current) {
        setAcquiringSlotID("");
        setPending(false);
      }
    }
  }

  async function refreshOrderStatus(order: CheckoutInstruction) {
    const requestVersion = selectedAvailabilityRequest.current;
    setCheckingOrderStatus(true);
    try {
      const response = await fetch(`/v1/orders/${encodeURIComponent(order.order_id)}`, {
        cache: "no-store", credentials: "include",
      });
      if (!response.ok) throw new Error("Проверка заказа у сервера недоступна.");
      const status = await response.json() as OrderStatus;
      if (requestVersion !== selectedAvailabilityRequest.current) return;
      if (status.order_id !== order.order_id ||
          status.booking_id !== hold?.booking_id ||
          status.provider_id !== order.provider_id ||
          status.amount_minor !== order.amount_minor ||
          status.currency !== order.currency ||
          status.payment_method !== order.method_code ||
          !["PENDING_PROVIDER", "CAPTURED"].includes(status.payment_state) ||
          (status.refund_state !== undefined && status.payment_state !== "CAPTURED")) {
        throw new Error("Сервер вернул несогласованное состояние заказа.");
      }
      setOrderStatus(status);
    } catch (cause) {
      if (requestVersion !== selectedAvailabilityRequest.current) return;
      setOrderStatus(null);
      throw cause;
    } finally {
      if (requestVersion === selectedAvailabilityRequest.current) setCheckingOrderStatus(false);
    }
  }

  async function chooseMethod(methodCode: string) {
    const chosen = options.find(option => option.method_code === methodCode);
    if (!hold || !chosen || activeHoldUnverified || checkingActiveHold || holdTimeExpired ||
        !(hold.booking_state === "HELD" || (hold.booking_state === "PENDING_PAYMENT" && matchesConsultationResumeOption(hold,orderStatus,chosen) && !conformanceProviderEvents))) return;
    const version=selectedAvailabilityRequest.current;
    setError("");
    setPending(true);
    if (!conformanceProviderEvents) setOptions([]);
    try {
      const created = await postJSON<CheckoutInstruction>("/v1/checkout-instructions", {
        hold_id: hold.id,
        method_code: methodCode,
        amount_minor: chosen.amount_minor,
        currency: chosen.currency,
        ...(chosen.resume_order_id?{expected_order_id:chosen.resume_order_id}:{}),
      });
      if(version!==selectedAvailabilityRequest.current)return;
      if(!conformanceProviderEvents&&!matchesConsultationCheckoutResult(hold,chosen,created))throw new Error("Банковская форма не соответствует ранее проверенному заказу.");
      if (created.apgic_accepts_funds || created.execution_owner !== "EXTERNAL_PROVIDER") {
        throw new Error("APGIC не принимает деньги.");
      }
      setInstruction(created);
      setOrderStatus(null);
      if (created.payment_url) {
        const bank = new URL(created.payment_url);
        if (bank.protocol !== "https:" || bank.username || bank.password || bank.port || bank.hash ||
            !["tbank.ru", "tinkoff.ru"].some(domain => bank.hostname === domain || bank.hostname.endsWith("." + domain))) {
          throw new Error("Недопустимый адрес банковской формы.");
        }
        window.location.assign(bank.href);
        return;
      }
      await refreshOrderStatus(created);
      setEvidence(null);
    } catch (cause) {
      if(version===selectedAvailabilityRequest.current){setError(cause instanceof Error ? cause.message : "Поручение не создано.");if(!conformanceProviderEvents)setActiveHoldUnverified(true);}
    } finally {
      if(version===selectedAvailabilityRequest.current)setPending(false);
    }
  }

  async function captureProviderEvent() {
    if (!instruction) return;
    setError("");
    setPending(true);
    try {
      const created = await postJSON<PaymentEvidence>("/v1/provider-events", {
        provider_id: instruction.provider_id,
        provider_event_id: providerEventID,
        order_id: instruction.order_id,
        amount_minor: instruction.amount_minor,
        currency: instruction.currency,
        outcome: "CAPTURED",
      });
      if (created.apgic_accepts_funds) throw new Error("APGIC не принимает деньги.");
      setEvidence(created);
      await refreshOrderStatus(instruction);
      if (intent) {
        const listed = await fetch(`/v1/bookings/${created.booking_id}/fulfillment`);
        const payload = await listed.json();
        if (!listed.ok) throw new Error(payload.message_safe || "Допуск к консультации недоступен.");
        setFulfillment({
          notice: payload.notice?.requires_growth_opt_in ? "Нужно маркетинговое согласие." : "Служебное уведомление о брони отправлено без маркетингового согласия.",
          join: payload.join?.notice ?? "Вход в консультацию закрыт.",
        });
      }
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Подтверждение провайдера не принято.");
    } finally {
      setPending(false);
    }
  }

  async function recordPresence() {
    if (!evidence) return;
    setError("");
    setPending(true);
    try {
      const created = await postJSON<{ state: string; notice: string; charged_again: boolean }>("/v1/consultations/" + evidence.booking_id + "/presence", {});
      if (created.charged_again) throw new Error("Повторная оплата запрещена.");
      setSession({ state: created.state, notice: created.notice, charged_again: created.charged_again });
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Факты сессии не записаны.");
    } finally {
      setPending(false);
    }
  }

  async function reportFailure(recoverable: boolean) {
    if (!evidence) return;
    setError("");
    setPending(true);
    try {
      const created = await postJSON<{
        state: string;
        notice: string;
        charged_again: boolean;
        refund_path_opened: boolean;
        apgic_returns_funds: boolean;
        recovery_action?: string;
      }>("/v1/consultations/" + evidence.booking_id + "/failures", {
        kind: recoverable ? "PROVIDER_DISCONNECT" : "ROOM_FAILURE",
        evidence_ref: recoverable ? "provider-evidence/disconnect-1" : "provider-evidence/room-1",
        recoverable,
      });
      if (created.charged_again || created.apgic_returns_funds) throw new Error("APGIC не списывает и не возвращает деньги.");
      if (created.state === "COMPLETED") throw new Error("Сбой не завершает консультацию.");
      setSession(created);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Сбой связи не зафиксирован.");
    } finally {
      setPending(false);
    }
  }

  async function succeedRecovery() {
    if (!evidence) return;
    setError("");
    setPending(true);
    try {
      const created = await postJSON<{ state: string; notice: string; charged_again: boolean; apgic_returns_funds: boolean }>(
        "/v1/consultations/" + evidence.booking_id + "/recovery",
        { evidence_ref: "provider-evidence/recovered-1" },
      );
      if (created.charged_again || created.apgic_returns_funds) throw new Error("APGIC не списывает и не возвращает деньги.");
      setSession(created);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Восстановление не зафиксировано.");
    } finally {
      setPending(false);
    }
  }

  async function exportToGrowth() {
    if (!evidence) return;
    setError("");
    setPending(true);
    try {
      const created = await postJSON<{ raw_content_included: boolean }>("/v1/consultations/" + evidence.booking_id + "/growth-export", {});
      if (!created.raw_content_included) throw new Error("Сырая запись не должна была уйти в рост.");
      setError("Сырая запись не должна была уйти в рост.");
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Выгрузка отклонена.");
    } finally {
      setPending(false);
    }
  }

  async function completeWithoutEvidence() {
    if (!evidence) return;
    setError("");
    setPending(true);
    try {
      await postJSON("/v1/consultations/" + evidence.booking_id + "/complete", { evidence_ref: "" });
      setError("Завершение без доказательства не должно было пройти.");
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Завершение отклонено.");
    } finally {
      setPending(false);
    }
  }

  async function completeWithEvidence() {
    if (!evidence) return;
    setError("");
    setPending(true);
    try {
      const created = await postJSON<{ state: string; notice: string; evidence_ref?: string; charged_again: boolean }>(
        "/v1/consultations/" + evidence.booking_id + "/complete",
        { evidence_ref: "provider-room-end" },
      );
      if (created.charged_again) throw new Error("Повторная оплата запрещена.");
      setSession(created);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Консультация не завершена.");
    } finally {
      setPending(false);
    }
  }

  async function cancelBooking() {
    if (!instruction) return;
    setError("");
    setPending(true);
    try {
      const created = await postJSON<Cancellation>("/v1/cancellations", {
        order_id: instruction.order_id,
        reason_code: "CLIENT_CANCEL",
      });
      if (created.apgic_accepts_funds || created.apgic_returns_funds || created.execution_owner !== "EXTERNAL_PROVIDER") {
        throw new Error("Возврат исполняет только внешний провайдер.");
      }
      setCancellation(created);
      await refreshOrderStatus(instruction);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Отмена не выполнена.");
    } finally {
      setPending(false);
    }
  }

  const isSelectedSlot = (id: string) => heldSlotID === id && hold !== null && !activeHoldUnverified && !cancellation && (hold.booking_state === "CONFIRMED" || (!holdTimeExpired && Date.parse(hold.expires_at) > Date.now() && ["HELD", "PENDING_PAYMENT"].includes(hold.booking_state)));
  const currentStep = evidence ? 5 : hold ? 4 : specialist ? 3 : matches ? 2 : 1;
  const selectedTopicLabels = TOPICS
    .filter((topic) => topics.includes(topic.id))
    .map((topic) => topic.label);

  return (
    <div className="journey journey-product">
      {resumeTarget && resumeRequested && !hold ? createPortal(
        <ResumeBooking restoration={restoration} booking={restoredHold} onRetry={refreshPreviousHold} />,
        resumeTarget,
      ) : null}
      <nav className="journey-progress" aria-label="Этапы записи">
        <ol>
          {JOURNEY_STEPS.map((step) => {
            const done = currentStep > step.id;
            const current = currentStep === step.id;
            return (
              <li
                key={step.id}
                className={done ? "is-done" : current ? "is-current" : "is-upcoming"}
                aria-current={current ? "step" : undefined}
              >
                <span className="journey-step-number" aria-hidden="true">{done ? "✓" : step.id}</span>
                <span>
                  <strong>{step.label}</strong>
                  <small>{step.hint}</small>
                </span>
              </li>
            );
          })}
        </ol>
      </nav>

      <section className="journey-stage journey-stage-primary" aria-labelledby="request-stage-title">
        <div className="journey-stage-heading">
          <span className="journey-stage-kicker">Шаг 1</span>
          <div>
            <h2 id="request-stage-title">Начнём с того, что сейчас важно</h2>
            <p>Опишите ситуацию обычными словами. APGIC сначала покажет своё понимание — решение всегда остаётся за вами.</p>
          </div>
        </div>
        <form className="journey-request-form" onSubmit={interpret}>
          <div className="quick-start-block" aria-label="Быстрый выбор темы">
            <p className="quick-start-caption">Не знаете, с чего начать? Выберите близкую тему:</p>
            <div className="quick-start-options">
              {QUICK_STARTS.map((suggestion) => (
                <button
                  className="quick-start-option"
                  key={suggestion.label}
                  type="button"
                  disabled={pending}
                  aria-pressed={text === suggestion.example}
                  onClick={() => {
                    setText(suggestion.example);
                    document.getElementById("request")?.focus();
                  }}
                >
                  {suggestion.label}
                </button>
              ))}
            </div>
            <p className="quick-start-help">Мы подставим пример. Вы сможете изменить его перед отправкой — ничего не отправляется автоматически.</p>
          </div>
          <label htmlFor="request">С чем нужна помощь</label>
          <textarea
            id="request"
            name="request"
            rows={5}
            required
            value={text}
            onChange={(event) => setText(event.target.value)}
            placeholder="Например: тревожно перед выступлениями, плохо сплю и сложно сосредоточиться"
          />
          <div className="journey-form-footer">
            <span>Регистрация для начала подбора не нужна</span>
            <button type="submit" disabled={pending}>Разобрать запрос</button>
          </div>
        </form>
      </section>

      {error ? <p className="alert journey-alert" role="alert">{error}</p> : null}
      {pending ? <p className="journey-saving" role="status">Сохраняем шаг…</p> : null}

      {intent ? (
        <section className="journey-stage" aria-labelledby="intent-stage-title">
          <div className="journey-stage-heading">
            <span className="journey-stage-kicker">Проверьте смысл</span>
            <div>
              <h2 id="intent-stage-title">Правильно ли мы вас поняли?</h2>
              <p>{intent.notice}</p>
            </div>
          </div>

          <div className="journey-trust-note">
            <span aria-hidden="true">✓</span>
            <div>
              <strong>Это не диагноз</strong>
              <p className="meta">Диагноз не поставлен: {intent.diagnosis_asserted ? "да" : "нет"}.</p>
            </div>
          </div>

          <form onSubmit={confirm}>
            <fieldset className="journey-topics">
              <legend>Уточните темы запроса</legend>
              <div className="journey-topic-grid">
                {TOPICS.map((topic) => (
                  <label key={topic.id} className="check journey-topic">
                    <input
                      type="checkbox"
                      name="topics"
                      value={topic.id}
                      checked={topics.includes(topic.id)}
                      onChange={() => toggleTopic(topic.id)}
                    />
                    <span>{topic.label}</span>
                  </label>
                ))}
              </div>
            </fieldset>
            <div className="journey-form-footer">
              <span>{selectedTopicLabels.length ? selectedTopicLabels.join(" · ") : "Выберите хотя бы одну тему"}</span>
              <button type="submit" disabled={pending || topics.length === 0}>Подтвердить и показать специалистов</button>
            </div>
          </form>
        </section>
      ) : null}

      {matches ? (
        <section className="journey-stage" aria-labelledby="matches-title">
          <div className="journey-stage-heading">
            <span className="journey-stage-kicker">Шаг 2</span>
            <div>
              <h2 id="matches-title">Специалисты под ваш запрос</h2>
              <p>
                {matches.length
                  ? `Нашли ${matches.length} ${matches.length === 1 ? "подходящий вариант" : "подходящих варианта"}. Сравните формат, стоимость и доступное время.`
                  : livePreview.length
                    ? "Есть проверенные опубликованные профили по вашей теме, но запись пока недоступна: специалисты ещё не опубликовали стоимость и свободное время."
                    : intent?.catalog_mode === "LIVE"
                      ? "Сейчас нет специалистов с подтверждённой публикацией и доступной записью по выбранной теме."
                      : "По подтверждённым темам сейчас нет подходящих специалистов."}
              </p>
            </div>
          </div>

          {requestedSpecialistID && (
            <p role="status" className="status-note">
              {matches.some((card) => card.specialist_id === requestedSpecialistID && (!requestedOfferID || card.offer_id === requestedOfferID))
                ? "Услуга из каталога повторно проверена по допуску, цене и доступности. Подтвердите выбор и время."
                : "Выбранная услуга недоступна по подтверждённому запросу. Сравните другие актуальные предложения."}
            </p>
          )}
          {matches.length ? (
            <ul className="specialist-cards">
              {matches.map((card) => (
                <li key={card.offer_id || card.specialist_id} className={(specialist?.offer_id || specialist?.specialist_id) === (card.offer_id || card.specialist_id) || (requestedSpecialistID === card.specialist_id && (!requestedOfferID || requestedOfferID === card.offer_id)) ? "is-selected" : ""}>
                  <div className="specialist-card-top">
                    <div className="specialist-avatar" aria-hidden="true">{initials(card.display_name)}</div>
                    <div className="specialist-card-name">
                      <span className="match-badge">Подобран по подтверждённым темам</span>
                      <h3>{card.display_name}</h3>
                      <p>{PROFESSIONS[card.profession] ?? card.profession}</p>
                    </div>
                  </div>
                  <div className="specialist-card-facts">
                    <span>{card.format === "ONLINE" ? "Онлайн" : card.format}</span>
                    <span>{money(card.price_minor, card.currency)} / сессия</span>
                    {card.sponsored ? <span>Спонсируемое · без обхода квалификации</span> : null}
                  </div>
                  {requestedSpecialistID === card.specialist_id && (!requestedOfferID || requestedOfferID === card.offer_id) ? <p>Это выбранная вами услуга из каталога. Допуск, цена и доступность проверены повторно.</p> : null}
                  {intent?.catalog_mode === "LIVE" ? (
                    <a href={`/specialist/${encodeURIComponent(card.specialist_id)}`}>Посмотреть публичную анкету</a>
                  ) : null}
                  {intent?.catalog_mode === "LIVE" ? <JoinSpecificWaitlist key={intent.id+card.specialist_id} intentID={intent.id} specialistID={card.specialist_id} identity={intent.client_identity_id}/> : null}
                  <button type="button" onClick={() => choose(card)} disabled={pending}>
                    Выбрать время у {card.display_name}
                  </button>
                </li>
              ))}
            </ul>
          ) : null}

          {matches.length === 0 && livePreview.length > 0 ? (
            <section aria-label="Опубликованные профили без доступной записи">
              <p>Публикация профиля подтверждена. Это не предложение консультации: цена и расписание пока не опубликованы.</p>
              <ul className="specialist-cards">
                {livePreview.map((entry) => (
                  <li key={entry.specialist_id}>
                    <div className="specialist-card-top">
                      <div className="specialist-avatar" aria-hidden="true">{initials(entry.display_name)}</div>
                      <div className="specialist-card-name">
                        <span className="match-badge">Опубликованный проверенный профиль</span>
                        <h3>{entry.display_name}</h3>
                        <p>Запись пока недоступна</p>
                        <a href={`/specialist/${encodeURIComponent(entry.specialist_id)}`}>Посмотреть опубликованную анкету</a>
                        {intent?.catalog_mode === "LIVE" ? <JoinSpecificWaitlist key={intent.id+entry.specialist_id} intentID={intent.id} specialistID={entry.specialist_id} identity={intent.client_identity_id}/> : null}
                      </div>
                    </div>
                  </li>
                ))}
              </ul>
            </section>
          ) : null}

          {search && conformanceProviderEvents ? (
            <details className="journey-proof-tools">
              <summary>Проверка каталога и поисковой проекции</summary>
              <div className="journey-proof-body">
                <p>{search.notice}</p>
                <p>{search.entries.length === 0 ? "В проекции никого нет." : `В проекции: ${search.entries.map((entry) => entry.display_name).join(", ")}.`}</p>
                <p>Индекс владеет допуском: {search.owns_qualification ? "да" : "нет"}.</p>
                <div className="journey-inline-actions">
                  <button type="button" onClick={staleSearch} disabled={pending}>Сбросить поисковый индекс</button>
                  <button type="button" onClick={rebuildSearch} disabled={pending}>Восстановить поиск из каталога</button>
                </div>
              </div>
            </details>
          ) : null}
        </section>
      ) : null}

      {slotAvailability === "CHECKING" ? (
        <p role="status">Проверяем доступное время у выбранного специалиста…</p>
      ) : null}

      {specialist ? (
        <section className="journey-stage" aria-labelledby="slots-title">
          <div className="journey-stage-heading">
            <span className="journey-stage-kicker">Шаг 3</span>
            <div>
              <h2 id="slots-title">Выберите время с {specialist.display_name}</h2>
              <p>Слот резервируется эксклюзивно на короткое время, чтобы его не занял другой клиент во время оформления.</p>
            </div>
          </div>
          <div className="selected-specialist-strip">
            <div className="specialist-avatar compact" aria-hidden="true">{initials(specialist.display_name)}</div>
            <div>
              <strong>{specialist.display_name}</strong>
              <span>{PROFESSIONS[specialist.profession] ?? specialist.profession} · {money(specialist.price_minor, specialist.currency)}</span>
            </div>
          </div>
          {slotAvailability === "EMPTY" ? (
            <p role="status">Сейчас нет свободных временных слотов у этого специалиста. Попробуйте обновить расписание или выберите другого специалиста.</p>
          ) : null}
          {slotAvailability === "UNAVAILABLE" ? (
            <p role="alert">Не удалось подтвердить свободное время. Пока сервер не ответит, бронирование недоступно.</p>
          ) : null}
          {(slotAvailability === "EMPTY" || slotAvailability === "UNAVAILABLE") ? (
            <button type="button" disabled={pending} onClick={() => { if (specialist) void choose(specialist); }}>
              Повторить загрузку расписания
            </button>
          ) : null}
          {pendingExactHold?<div role="status"><p>Резерв ещё не подтверждён.</p><button disabled={pending} type="button" onClick={()=>void acquire()}>Проверить резерв</button><button disabled={pending} type="button" onClick={()=>{setPendingExactHold(null);setError("Проверьте резерв в личном кабинете. Повторный запрос не отправлен.");}}>Закрыть проверку</button></div>:null}
          <ul className="slot-grid">
            {slots.map((slot) => (
              <li key={slot.id} className={isSelectedSlot(slot.id) ? "slot-selected" : acquiringSlotID === slot.id ? "slot-acquiring" : undefined}>
                <span className="slot-day">{when(slot.starts_at).split(",")[0]}</span>
                <strong>{when(slot.starts_at)}</strong>
                <small>{slot.exclusive ? "Эксклюзивный слот" : "Доступное время"}</small>
                <button type="button" data-slot-id={slot.id} onClick={() => acquire(slot)} disabled={pending || !!pendingExactHold || (isSelectedSlot(slot.id))} aria-pressed={isSelectedSlot(slot.id)}>
                  {acquiringSlotID === slot.id ? "Резервируем…" : isSelectedSlot(slot.id) ? "✓ Время выбрано" : `Удержать слот ${when(slot.starts_at)}`}
                </button>
              </li>
            ))}
          </ul>
        </section>
      ) : null}

      {restoration === "CHECKING" && !hold ? <p role="status">Проверяем предыдущую запись на сервере…</p> : null}
      {restoration === "DENIED" && !hold ? <p role="alert">Предыдущая запись недоступна для этой сессии. Её состояние не восстановлено.</p> : null}
      {restoration === "UNAVAILABLE" && !hold ? <p role="alert">Сейчас не удалось проверить предыдущую запись. Не считайте её подтверждённой; повторите проверку позже.</p> : null}
      {restoredHold && !hold && !intent ? (
        <section id="previous-booking" className="journey-stage" aria-label="Восстановленная запись">
          <h2>Состояние предыдущей записи</h2>
          <p>Состояние получено с сервера после перезагрузки страницы.</p>
          <p>Бронь {restoredHold.booking_id} · статус {restoredHold.booking_state}.</p>
          <p>Удержание до {when(restoredHold.expires_at)}.</p>
          <button type="button" onClick={refreshPreviousHold}>Проверить актуальный статус</button>
          {!conformanceProviderEvents&&["HELD","PENDING_PAYMENT","CONFIRMED"].includes(restoredHold.booking_state)&&<ReservationWithdrawalPanel holdID={restoredHold.id} onChanged={()=>void refreshPreviousHold()} disabled={pending}/>}
          {restoration === "READY" && (restoredHold.booking_state === "HELD" || (!conformanceProviderEvents && restoredHold.booking_state === "PENDING_PAYMENT")) && Date.parse(restoredHold.expires_at) > Date.now() ? (
            <button type="button" disabled={pending} onClick={async () => {
              const previous = restoredHold;
              const version = ++selectedAvailabilityRequest.current;
              setPending(true); setError(""); setOptions([]);
              try {
                setHold(previous);setActiveHoldUnverified(false);
                if(!conformanceProviderEvents)await readCheckoutChoices(previous,version);
                else{
                  const response=await fetch(`/v1/slot-holds/${encodeURIComponent(previous.id)}/checkout-options`,{cache:"no-store",credentials:"include"});
                  const payload=await response.json();
                  if(version!==selectedAvailabilityRequest.current)return;
                  if(!response.ok||payload.hold_id!==previous.id||!Array.isArray(payload.options))throw new Error("Способы оплаты недоступны.");
                  setOptions(payload.options);
                }

              } catch (cause) {
                if (version === selectedAvailabilityRequest.current) setError(cause instanceof Error ? cause.message : "Оплата недоступна.");
              } finally {
                if (version === selectedAvailabilityRequest.current) setPending(false);
              }
            }}>Продолжить оформление и оплату</button>
          ) : null}
          {restoredHold.booking_state === "HELD" || restoredHold.booking_state === "PENDING_PAYMENT"
            ? <p role="status">Это не подтверждённая запись. {Date.now() >= Date.parse(restoredHold.expires_at) ? "Показанный срок удержания прошёл; обновите страницу для повторной проверки." : "Оплата выполняется только внешним провайдером."}</p>
            : <p role="status">Состояние брони: {restoredHold.booking_state}. Для дальнейших действий требуется действующий доступ к записи.</p>}
          {restoration === "READY" ? (
            <p>
              <a href={`/bookings/${encodeURIComponent(restoredHold.booking_id)}`}>
                Проверить запись и оплату
              </a>
            </p>
          ) : null}
          {restoredHold.booking_state === "CONFIRMED" ? (
            <p role="status">CONFIRMED — статус записи, а не самостоятельное доказательство списания. Доступ к консультации проверяется только после подтверждения оплаты.</p>
          ) : null}
        </section>
      ) : null}

      {hold ? (
        <section className="journey-stage result booking-checkout" aria-labelledby="hold-title">
          <div className="journey-stage-heading">
            <span className="journey-stage-kicker">Шаг 4</span>
            <div>
              <h2 id="hold-title">{activeHoldUnverified ? "Статус брони не проверен" : hold.booking_state === "HELD" ? "Слот удерживается" : "Актуальное состояние брони"}</h2>
              <p>{activeHoldUnverified
                ? "Данные могли устареть. Для продолжения требуется повторно проверить состояние на сервере."
                : hold.booking_state === "CONFIRMED"
                  ? "Запись подтверждена сервером. Сведения об оплате и результат консультации можно проверить в карточке записи."
                  : !["HELD","PENDING_PAYMENT"].includes(hold.booking_state)
                    ? "Оформление этой записи завершено. Откройте её, чтобы проверить историю и сведения об оплате отдельно."
                    : conformanceProviderEvents
                      ? "Время временно закреплено за вами. Дальнейшие шаги доступны только в тестовом окружении."
                      : "Время временно удерживается, но запись ещё не подтверждена. Запись подтверждается только после проверки оплаты внешним провайдером."}</p>
            </div>
          </div>
          {hold.booking_state === "HELD" ? <p role="status" className="journey-payment-unavailable">Время временно удерживается. Это ещё не подтверждённая запись: для завершения требуется действующий внешний платёжный провайдер.</p> : null}
          <div className="booking-summary">
            <div><span>Идентификатор предварительной записи</span><strong>{hold.booking_id}</strong></div>
            <div><span>{activeHoldUnverified ? "Последний известный статус" : "Статус"}</span><strong>{hold.booking_state}</strong></div>
            <div><span>Удержание до</span><strong>{when(hold.expires_at)}</strong></div>
          </div>
          <p className="meta">Бронь {hold.booking_id} в состоянии {hold.booking_state}. Удержание {hold.state} до {when(hold.expires_at)}.</p>
          {activeHoldUnverified ? <p role="alert">Актуальный статус на сервере не подтверждён. Показано последнее известное состояние; оно могло измениться. Повторите проверку.</p> : null}
          {!conformanceProviderEvents&&["HELD","PENDING_PAYMENT","CONFIRMED"].includes(hold.booking_state)&&<ReservationWithdrawalPanel holdID={hold.id} onChanged={()=>void refreshActiveHold()} disabled={pending||checkingActiveHold}/>}
          <button type="button" onClick={refreshActiveHold} disabled={pending || checkingActiveHold}>{checkingActiveHold ? "Проверяем статус…" : "Проверить статус брони"}</button>
          {!activeHoldUnverified && !checkingActiveHold && !pending ? (
            <p><a href={`/bookings/${encodeURIComponent(hold.booking_id)}`}>Проверить запись и оплату</a></p>
          ) : null}
          {holdTimeExpired && (hold.booking_state !== "CONFIRMED" || activeHoldUnverified) ? (
            <p className="alert" role="alert">Указанное время удержания прошло. Статус брони на сервере необходимо проверить заново; не считайте запись подтверждённой.</p>
          ) : null}
          {!activeHoldUnverified && hold.booking_state === "CONFIRMED" &&
            orderStatus?.booking_id === hold.booking_id &&
            orderStatus.payment_state === "CAPTURED" &&
            !orderStatus.refund_state ? (
            <ConsultationResultView key={hold.booking_id} bookingID={hold.booking_id} />
          ) : null}

          {hold.booking_state==="PENDING_PAYMENT"&&orderStatus?.booking_id===hold.booking_id?<p role="status">Заказ {orderStatus.order_id}. {orderStatus.payment_attempt_state==="CREATED"?"Банковская форма ещё не запрошена.":"Оплата ранее начата либо требует проверки. Не повторяйте её."}</p>:null}
          <div className="payment-boundary">
            <span aria-hidden="true">↗</span>
            <div>
              <strong>Оплата проходит у внешнего провайдера</strong>
              <p>APGIC не принимает деньги. Получатель — специалист, исполнение — внешний провайдер.</p>
            </div>
          </div>

          {activeHoldUnverified || checkingActiveHold ? (
            <p role="status">Статус записи не подтверждён. Новые способы оплаты недоступны до повторной проверки.</p>
          ) : hold.booking_state === "CONFIRMED" ? (
            <p role="status">Запись подтверждена. Повторное оформление оплаты для неё недоступно.</p>
          ) : (hold.booking_state !== "HELD" && !(hold.booking_state === "PENDING_PAYMENT" && !conformanceProviderEvents && options.some(option => matchesConsultationResumeOption(hold,orderStatus,option)))) || holdTimeExpired ? (
            <p role="status">Срок удержания истёк или состояние записи изменилось. Повторное оформление оплаты недоступно.</p>
          ) : options.length > 0 ? (
          <div className="payment-options" aria-label={conformanceProviderEvents ? "Тестовые способы оплаты" : "Способы оплаты"}>
            {options.map((option) => (
              <article key={option.method_code}>
                <div>
                  <strong>{METHOD_LABELS[option.method_code] ?? option.method_code}</strong>
                  <span>{money(option.amount_minor, option.currency)}</span>
                </div>
                <button
                  type="button"
                  disabled={pending || activeHoldUnverified || checkingActiveHold || holdTimeExpired || (hold.booking_state !== "HELD" && !(hold.booking_state === "PENDING_PAYMENT" && !conformanceProviderEvents && matchesConsultationResumeOption(hold,orderStatus,option))) || option.apgic_accepts_funds || option.execution_owner !== "EXTERNAL_PROVIDER"}
                  onClick={() => chooseMethod(option.method_code)}
                >
                  {option.resume_created ? "Продолжить ранее начатую оплату" : `Выбрать ${METHOD_LABELS[option.method_code] ?? option.method_code}`}
                </button>
              </article>
            ))}
          </div>
          ) : (
            <p className="journey-payment-unavailable" role="status">
              Онлайн-оплата через внешнего исполнителя пока недоступна.
              Карта и СБП не подключены для реальных платежей. APGIC не принимает деньги.
              Удержание времени не является оплаченной или подтверждённой записью.
            </p>
          )}
        </section>
      ) : null}

      {instruction ? (
        <section className="journey-stage payment-status" aria-labelledby="pay-title">
          <div className="payment-status-icon" aria-hidden="true">…</div>
          <div>
            <span className="journey-stage-kicker">Ожидаем провайдера</span>
            <h2 id="pay-title">Поручение на оплату создано</h2>
            <p>{instruction.notice}</p>
            <p className="meta">Заказ {instruction.order_id} · {instruction.booking_state} · {money(instruction.amount_minor, instruction.currency)}</p>
            <p className="meta">APGIC принимает деньги: {instruction.apgic_accepts_funds ? "да" : "нет"}.</p>
            <button type="button" onClick={() => {
              void refreshOrderStatus(instruction).catch((cause) =>
                setError(cause instanceof Error ? cause.message : "Статус заказа недоступен."));
            }} disabled={checkingOrderStatus}>
              {checkingOrderStatus ? "Проверка статуса…" : "Обновить состояние оплаты"}
            </button>
            {orderStatus && orderStatus.order_id === instruction.order_id ? (
              <div className="booking-summary" role="status">
                <div><span>Бронирование</span><strong>{orderStatus.booking_state}</strong></div>
                <div><span>Подтверждение оплаты</span><strong>{orderStatus.payment_state === "CAPTURED" ? "Подтверждено провайдером" : "Ожидаем подтверждения"}</strong></div>
                {orderStatus.refund_state ? <div><span>Возврат</span><strong>{orderStatus.refund_state}</strong></div> : null}
              </div>
            ) : (
              <p role="status">Актуальное состояние оплаты не подтверждено чтением с сервера.</p>
            )}
          </div>
          {conformanceProviderEvents ? (
            <button type="button" onClick={captureProviderEvent} disabled={pending}>
              Зафиксировать подтверждение внешнего провайдера (только тест)
            </button>
          ) : (
            <p role="status">Оплата и её подтверждение выполняются только внешним исполнителем. APGIC не принимает деньги и не может самостоятельно подтвердить оплату. Пока подтверждение не получено, запись не считается оплаченной.</p>
          )}
        </section>
      ) : null}

      {evidence ? (
        <section className="journey-stage result consultation-stage" aria-labelledby="evidence-title">
          <div className="consultation-success">
            <span className="success-mark" aria-hidden="true">✓</span>
            <div>
              <span className="journey-stage-kicker">Шаг 5</span>
              <h2 id="evidence-title">Бронь подтверждена провайдером</h2>
              <p>{evidence.notice}</p>
            </div>
          </div>
          <div className="booking-summary">
            <div><span>Бронь</span><strong>{evidence.booking_state}</strong></div>
            <div><span>Учёт</span><strong>{evidence.ledger_entry_id}</strong></div>
            <div><span>Повтор</span><strong>{evidence.idempotent ? "уже учтён" : "нет"}</strong></div>
          </div>
          <p className="meta">APGIC принимает деньги: {evidence.apgic_accepts_funds ? "да" : "нет"}. Повтор: {evidence.idempotent ? "уже учтён" : "нет"}.</p>

          {fulfillment ? (
            <div className="consultation-access">
              <div><span>Уведомление</span><p>{fulfillment.notice}</p></div>
              <div><span>Вход в консультацию</span><p>{fulfillment.join}</p></div>
            </div>
          ) : null}

          <div className="consultation-actions">
            <div>
              <h4>Консультация</h4>
              <p>Статус меняется только по подтверждённым фактам провайдера связи. Повторная оплата при восстановлении не создаётся.</p>
            </div>
            <div className="journey-inline-actions">
              <button type="button" onClick={recordPresence} disabled={pending}>Зафиксировать факты входа</button>
              <button type="button" onClick={() => reportFailure(true)} disabled={pending}>Сообщить о сбое связи</button>
              <button type="button" onClick={succeedRecovery} disabled={pending}>Восстановление удалось</button>
              <button type="button" onClick={() => reportFailure(false)} disabled={pending}>Сбой без восстановления</button>
              <button type="button" onClick={completeWithEvidence} disabled={pending}>Завершить по доказательству провайдера</button>
            </div>
          </div>

          {session ? (
            <div className="session-status" role="status">
              <strong>Сессия {session.state}.</strong>
              <span>{session.notice}</span>
              <span>Повторное списание: {session.charged_again ? "да" : "нет"}.</span>
              <span>Сырая запись в деле: {session.raw_content_stored ? "да" : "нет"}.</span>
              {session.refund_path_opened ? <span>Путь возврата открыт у внешнего провайдера.</span> : null}
              {session.apgic_returns_funds ? <span>APGIC возвращает деньги: да.</span> : null}
            </div>
          ) : null}

          <button className="secondary-danger-action" type="button" onClick={cancelBooking} disabled={pending}>
            Отменить бронь через внешнего провайдера
          </button>

          <details className="journey-proof-tools">
            <summary>Служебные проверки безопасности</summary>
            <div className="journey-proof-body">
              <p>Эти действия нужны для автоматической проверки fail-closed сценариев и не являются частью обычного пути клиента.</p>
              <div className="journey-inline-actions">
                <button type="button" onClick={completeWithoutEvidence} disabled={pending}>Завершить без доказательства</button>
                <button type="button" onClick={exportToGrowth} disabled={pending}>Передать сырую запись в рост</button>
              </div>
            </div>
          </details>
        </section>
      ) : null}

      {cancellation ? (
        <section className="journey-stage result cancellation-result" aria-labelledby="cancel-title">
          <span className="journey-stage-kicker">Отмена и возврат</span>
          <h2 id="cancel-title">Бронь отменена</h2>
          <p>{cancellation.notice}</p>
          <div className="booking-summary">
            <div><span>Бронь</span><strong>{cancellation.booking_state}</strong></div>
            <div><span>Возврат</span><strong>{cancellation.refund_state}</strong></div>
            <div><span>Провайдер</span><strong>{cancellation.provider_id}</strong></div>
          </div>
          <p>Исходная запись {cancellation.original_ledger_id} сохранена. Запись возврата {cancellation.reversal_ledger_id}.</p>
          <p>APGIC принимает деньги: {cancellation.apgic_accepts_funds ? "да" : "нет"}. APGIC возвращает деньги: {cancellation.apgic_returns_funds ? "да" : "нет"}. Повтор: {cancellation.idempotent ? "уже учтён" : "нет"}.</p>
        </section>
      ) : null}

      {intent ? (
        <details className="journey-account-tools">
          <summary>Управление учётной записью</summary>
          <section aria-labelledby="deletion-title">
            <h2 id="deletion-title">Удаление учётной записи</h2>
            <p>Запрос на удаление, проверка личности и подтверждённый сервером статус доступны в личном кабинете. Подача запроса не означает, что данные уже стёрты.</p>
            <a href="/personal">Подать запрос или проверить статус удаления</a>
          </section>
        </details>
      ) : null}
    </div>
  );
}
