"use client";

import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type {
  ConsultationReadySnapshot as Readiness,
  ConsultationClientOutcome as Outcome,
  ConsultationJoinGrant,
} from "../../../packages/contracts/src/generated/apgic-v1";

import {createConsultationViewAuthority,consultationMayRequestRoom,consultationOwnReadinessConfirmed,consultationReadinessMessage,confirmConsultationReadinessWithReadback,consultationJoinAuthorityChanged,consultationJoinMustRenewKey,requireConsultationReadiness,requireConsultationRoomGrant,requireProviderConsultationResult,readBoundedConsultationEvidence,consultationMayReportOutcome,readBoundedConsultationOutcome,prepareConsultationOutcome,submitVerifiedConsultationOutcome,type ConsultationOutcomeDraft} from "../../../packages/contracts/src/consultation-access";

export default function ConsultationJourney({ bookingID,reviewOnly=false,roomActionsAllowed=true }: { bookingID: string;reviewOnly?:boolean;roomActionsAllowed?:boolean }) {
  const [ready, setReady] = useState<Readiness | null>(null);
  const [status, setStatus] = useState("");
  const [busy, setBusy] = useState(false);
  const [joinGrant, setJoinGrant] = useState<ConsultationJoinGrant | null>(null);
  const authority = useRef(createConsultationViewAuthority()).current;
  const locked = useRef(false);
  const pendingReady = useRef<Readiness["role"] | null>(null);

  const [providerTerminal,setProviderTerminal]=useState(false);
  const [verifiedCompletion, setVerifiedCompletion] = useState(false);
  const pendingFeedback = useRef<ConsultationOutcomeDraft | null>(null);
  const pendingJoinKey = useRef<string | null>(null);
  const [progress, setProgress] = useState("");
  const [satisfaction, setSatisfaction] = useState("");
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const [outcomeStatus, setOutcomeStatus] = useState("");
  const [outcomeRead,setOutcomeRead]=useState<"loading"|"ready"|"error">("loading");
  const [outcomeRevision,setOutcomeRevision]=useState(0);
  const [formOpen,setFormOpen]=useState(false);
  const [outcomePending,setOutcomePending]=useState(false);
  useLayoutEffect(()=>{authority.invalidate();locked.current=false;pendingReady.current=null;setBusy(false);setReady(null);setJoinGrant(null);setVerifiedCompletion(false);setOutcome(null);setFormOpen(false);return()=>authority.invalidate();},[authority,bookingID,reviewOnly]);
  useEffect(() => {
    let active = true;
    setReady(null); setOutcome(null); setStatus(""); setOutcomeStatus(""); setVerifiedCompletion(false);setProviderTerminal(false);
    setJoinGrant(null);
    pendingFeedback.current = null;
    setOutcomePending(false);setOutcomeRead("loading");setFormOpen(false);setProgress("");setSatisfaction("");
    pendingJoinKey.current = null;
    // The specialist may confirm after the client. Reconcile both readiness
    // acknowledgments from PostgreSQL while the booking is open; no reload or
    // browser-local presence inference is required.
    let reading = false;
    async function refreshReadiness() {
      if (!active || locked.current || reading) return;
      const current = authority.capture();
      reading = true;
      try {
        const payload = await readBoundedConsultationEvidence(bookingID,signal=>fetch(`/v1/consultations/${encodeURIComponent(bookingID)}/ready`,{
          credentials:"include",cache:"no-store",signal,redirect:"error",
        }),requireConsultationReadiness);
        if (!active || !current()) return;
        setReady(payload);
        setStatus(previous=>previous==="Готовность пока нельзя проверить."?"":previous);
        if(pendingReady.current&&consultationOwnReadinessConfirmed(payload,pendingReady.current)){pendingReady.current=null;setStatus(consultationReadinessMessage(payload));}
        if (!consultationMayRequestRoom(payload)) setJoinGrant(null);
        let data;
        try{
          data=await readBoundedConsultationEvidence(bookingID,signal=>fetch(`/v1/consultations/${encodeURIComponent(bookingID)}/result`,{credentials:"include",cache:"no-store",signal,redirect:"error"}),requireProviderConsultationResult);
        }catch(error){
          if(!active||!current())return;
          if(error instanceof Error&&["CONSULT_NOT_FOUND","CONSULT_UNAVAILABLE"].includes(error.message)){
            setVerifiedCompletion(false);setOutcome(null);return;
          }
          throw error;
        }
        if (!active || !current()) return;
        const ended = data.state === "COMPLETED";
        const terminal=ended||data.state==="TECHNICAL_FAILURE";
        setProviderTerminal(terminal);
        if(terminal)setJoinGrant(null);
        setVerifiedCompletion(consultationMayReportOutcome(payload,data,bookingID));
        if (!ended) setOutcome(null);
      } catch {
        if (active && current()) {
          setReady(null);setJoinGrant(null);setVerifiedCompletion(false);setOutcome(null);
          setStatus("Готовность пока нельзя проверить.");
        }
      } finally { reading = false; }
    }
    void refreshReadiness();
    const timer=setInterval(()=>void refreshReadiness(),12_000);
    const foreground=()=>{if(document.visibilityState==="visible")void refreshReadiness();};
    document.addEventListener("visibilitychange",foreground);
    return () => {active=false;clearInterval(timer);document.removeEventListener("visibilitychange",foreground);};
  }, [bookingID, authority,reviewOnly]);
  useEffect(()=>{
    if(!joinGrant)return;
    // Browser timers clamp long intervals; never accidentally retain an
    // expired grant on a backgrounded tab or after an earlier booking opens.
    const timer=setTimeout(()=>{if(Date.parse(joinGrant.credential_expires_at)<=Date.now())pendingJoinKey.current=null;setJoinGrant(null);},Math.min(2147483647,Math.max(0,Date.parse(joinGrant.credential_expires_at)-Date.now())));
    return()=>clearTimeout(timer);
  },[joinGrant]);

  useEffect(() => {
    if (!verifiedCompletion) {setOutcome(null);setFormOpen(false);setOutcomeRead("loading");pendingFeedback.current=null;setOutcomePending(false);return;}
    let active=true;const current=authority.capture();setOutcomeRead("loading");setFormOpen(false);
    void readBoundedConsultationOutcome(bookingID,signal=>fetch(`/v1/consultations/${encodeURIComponent(bookingID)}/outcome`,{credentials:"include",cache:"no-store",redirect:"error",signal}))
      .then(payload=>{if(active&&current()){setOutcome(payload);setOutcomeRead("ready");setFormOpen(payload===null);}})
      .catch(()=>{if(active&&current()){setOutcome(null);setOutcomeRead("error");}});
    return()=>{active=false;};
  },[bookingID,verifiedCompletion,authority,outcomeRevision]);

  async function confirmReady() {
    if(reviewOnly||!roomActionsAllowed||locked.current || !ready)return;
    authority.invalidate();const current=authority.capture();locked.current=true;
    const role=ready.role;pendingReady.current=null;
    setBusy(true);setStatus("");
    try {
      const readReady=async(method:"POST"|"GET")=>{
        const response=await fetch(`/v1/consultations/${encodeURIComponent(bookingID)}/ready`,{
          method,credentials:"include",cache:"no-store",...(method==="POST"?{headers:{"X-APGIC-Request":"consultation-v1"}}:{}),
        });
        if(response.status===401||response.status===403)throw Error("CONSULT_SESSION_REQUIRED");
        if(response.status===404)throw Error("CONSULT_NOT_FOUND");
        if(response.status===409)throw Error("CONSULT_READY_WINDOW_CLOSED");
        if(response.status>=500)throw Error("CONSULT_UNAVAILABLE");
        if(!response.ok)throw Error("CONSULT_READINESS_UNCONFIRMED");
        return response.json();
      };
      const payload=await confirmConsultationReadinessWithReadback(bookingID,role,current,()=>readReady("POST"),()=>readReady("GET"),()=>{pendingReady.current=role;});
      if(current()&&payload){pendingReady.current=null;setReady(payload);setStatus(consultationReadinessMessage(payload));}
    } catch {if(current()){setReady(null);setJoinGrant(null);setStatus("Не удалось подтвердить готовность. Проверьте, что запись подтверждена и до начала осталось не более 15 минут.");}}
    finally {if(current()){locked.current=false;setBusy(false);}}
  }
  async function requestGrant(key:string) {
    const response=await fetch(`/v1/consultations/${encodeURIComponent(bookingID)}/join`,{
      method:"POST",credentials:"include",cache:"no-store",
      headers:{"X-APGIC-Request":"consultation-v1","Idempotency-Key":key},
    });
    if(await consultationJoinAuthorityChanged(response))throw Error("COMM_JOIN_AUTHORITY_CHANGED");
    if(!response.ok)throw Error("NO_VALID_GRANT");
    return requireConsultationRoomGrant(await response.json(),bookingID);
  }
  async function startJoin() {
    if(reviewOnly||!roomActionsAllowed||locked.current || providerTerminal || !consultationMayRequestRoom(ready))return;
    authority.invalidate();const current=authority.capture();locked.current=true;
    pendingReady.current=null;setBusy(true);setJoinGrant(null);setStatus("");
    try {
      const key=pendingJoinKey.current??`consultation-join:${crypto.randomUUID()}`;
      pendingJoinKey.current=key;
      const grant=await requestGrant(key);
      if(current()){setJoinGrant(grant);setStatus("Доступ к комнате выдан внешним сервисом связи.");}
    }catch(error){if(current()){
      if(consultationJoinMustRenewKey(error)){pendingJoinKey.current=null;setStatus("Доступ к комнате изменился. Повторите вход. Повторная оплата не нужна.");}
      else setStatus("Вход пока не подтверждён. Проверьте время записи и подключение сервиса связи. Повторная оплата не нужна.");
    }}
    finally{if(current()){locked.current=false;setBusy(false);}}
  }
  async function openRoom(){
    if(reviewOnly||!roomActionsAllowed||locked.current||providerTerminal||!joinGrant||!consultationMayRequestRoom(ready)||!pendingJoinKey.current)return;
    // Revalidate the canonical entitlement at the point of use; do not expose
    // a reusable bearer URL in the DOM. Replay the already-issued grant key.
    const popup=window.open("about:blank","_blank");
    if(!popup){setStatus("Разрешите открытие новой вкладки и повторите вход.");return;}
    popup.opener=null;
    authority.invalidate();const current=authority.capture();locked.current=true;
    setBusy(true);setStatus("");
    try{
      requireConsultationRoomGrant(joinGrant,bookingID);
      const grant=await requestGrant(pendingJoinKey.current);
      if(!current()){popup.close();return;}
      // Same idempotency key is committed by the owner; do not create a new
      // provider grant merely because the user clicked the handoff button.
      const handoff=popup.document.createElement("a");
      handoff.href=grant.join_uri;handoff.referrerPolicy="no-referrer";handoff.rel="noreferrer noopener";
      popup.document.body.append(handoff);handoff.click();
      setJoinGrant(null);pendingJoinKey.current=null;
      setStatus("Комната открыта. Подключение подтверждает медиапровайдер.");
    }catch(error){popup.close();if(current()){
      if(consultationJoinMustRenewKey(error)||Date.parse(joinGrant.credential_expires_at)<=Date.now())pendingJoinKey.current=null;
      setJoinGrant(null);setStatus("Вход больше не подтверждён. Проверьте доступ и повторите попытку.");
    }}
    finally{if(current()){locked.current=false;setBusy(false);}}
  }

  async function reportOutcome() {
    if(locked.current||!verifiedCompletion||ready?.role!=="CLIENT"||outcomeRead!=="ready"||!formOpen||!progress||!satisfaction)return;
    authority.invalidate();const current=authority.capture();locked.current=true;
    setBusy(true);setOutcomeStatus("");
    const read=async(segment:string,signal:AbortSignal)=>{const r=await fetch(`/v1/consultations/${encodeURIComponent(bookingID)}/${segment}`,{credentials:"include",cache:"no-store",redirect:"error",signal});if(!r.ok)throw Error("CONSULT_ACCESS_CHANGED");return r.json();};
    try {
      const draft=pendingFeedback.current??prepareConsultationOutcome(bookingID,Number(progress),Number(satisfaction),outcome);
      pendingFeedback.current=draft;setOutcomePending(true);
      const saved=await submitVerifiedConsultationOutcome(bookingID,draft,current,
        async signal=>requireConsultationReadiness(await read("ready",signal),bookingID),
        async signal=>requireProviderConsultationResult(await read("result",signal),bookingID),
        async (payload,signal)=>{const r=await fetch(`/v1/consultations/${encodeURIComponent(bookingID)}/outcome`,{method:"POST",credentials:"include",cache:"no-store",redirect:"error",signal,headers:{"Content-Type":"application/json","X-APGIC-Request":"consultation-v1"},body:JSON.stringify(payload)});if(!r.ok)throw Error("NOT_SAVED");return r.json();});
      if(!current()||!saved)return;
      setOutcome(saved);pendingFeedback.current=null;setOutcomePending(false);setFormOpen(false);setProgress("");setSatisfaction("");setOutcomeStatus("Ваш отклик сохранён.");
    } catch(error) {if(current()){
      if(error instanceof Error&&error.message==="CONSULT_ACCESS_CHANGED"){setVerifiedCompletion(false);setOutcome(null);setReady(null);setStatus("Доступ к завершённой консультации больше не подтверждён.");}
      setOutcomeStatus("Сохранение не подтверждено. Повторите отправку той же оценки.");
    }} finally{if(current()){locked.current=false;setBusy(false);}}
  }

  return (
    <section className="journey-stage" aria-label="Готовность участников и личный отклик">
      <h3>Подготовка к консультации</h3>
      <p>Отметка «Я готов» не означает подключения к комнате или проведения консультации. Вход и завершение подтверждает внешний сервис связи.</p>
      {ready ? (
        <div aria-live="polite">
          <p>Клиент: {ready.client_ready_at ? "готов" : "готовность не подтверждена"}.
            Специалист: {ready.specialist_ready_at ? "готов" : "готовность не подтверждена"}.</p>
          {!ready.client_ready_at || !ready.specialist_ready_at ?
            <p role="status">Ожидаем отметки готовности обеих сторон. Состояние обновляется автоматически.</p> : null}
          <p>Окно готовности: {new Date(ready.opens_at).toLocaleString("ru-RU")} – {new Date(ready.closes_at).toLocaleString("ru-RU")}.</p>
          {ready.consultation_state === "TECHNICAL_FAILURE" ?
            <p role="alert">Медиасервис подтвердил технический сбой. Повторная выдача токена заблокирована. Возврат или перенос оформляется через владельца бронирования. <a href="#booking-service-report">Запросить разбор технического сбоя</a></p> : null}
          {ready.consultation_state === "COMPLETED" ?
            <p role="status">Медиасервис подтвердил завершение консультации.</p> : null}
          {!reviewOnly && roomActionsAllowed && !providerTerminal && ready.booking_state === "CONFIRMED" &&
            ready.consultation_state !== "COMPLETED" &&
            ready.consultation_state !== "TECHNICAL_FAILURE" ? (
            <>
              <button type="button" disabled={busy} onClick={() => void confirmReady()}>Я готов</button>
              {((ready.role === "CLIENT" && ready.client_ready_at) ||
                (ready.role === "SPECIALIST" && ready.specialist_ready_at)) &&
                ready.client_ready_at && ready.specialist_ready_at ? (
                <button type="button" disabled={busy} onClick={() => void startJoin()}>Получить вход в консультацию</button>
              ) : null}
              {joinGrant ? <p><button type="button" disabled={busy} onClick={()=>void openRoom()}>Открыть защищённую комнату</button></p> : null}
            </>
          ) : null}
        </div>
      ) : null}
      {status ? <p role="status">{status}</p> : null}
      {verifiedCompletion ? (
        <div>
          <h3>Мой отклик после консультации</h3>
          <p>Это ваша субъективная оценка, не медицинское подтверждение результата. Аудио и текст беседы не собираются.</p>
          {outcome ? (
            <p role="status">Последняя оценка: изменение {outcome.progress}; удовлетворённость подбором {outcome.match_satisfaction} из 5.</p>
          ) : null}
          {outcomeRead==="loading"?<p role="status">Проверяем сохранённый отклик…</p>:null}
          {outcomeRead==="error"?<div><p role="alert">Не удалось проверить сохранённые оценки.</p><button type="button" onClick={()=>setOutcomeRevision(v=>v+1)}>Повторить проверку отклика</button></div>:null}
          {outcomeRead==="ready"&&outcome&&!formOpen?<button type="button" onClick={()=>{setProgress("");setSatisfaction("");setFormOpen(true);setOutcomeStatus("");}}>Добавить новый отклик</button>:null}
          {outcomeRead==="ready"&&formOpen?<>
          <label>Изменение состояния
            <select value={progress} disabled={busy||outcomePending} onChange={(e) => setProgress(e.target.value)}>
              <option value="">Выберите оценку</option><option value="-2">Значительно хуже</option><option value="-1">Хуже</option>
              <option value="0">Без изменений</option><option value="1">Лучше</option><option value="2">Значительно лучше</option>
            </select>
          </label>
          <label>Насколько подошёл специалист
            <select value={satisfaction} disabled={busy||outcomePending} onChange={(e) => setSatisfaction(e.target.value)}>
              <option value="">Выберите оценку</option>{[1,2,3,4,5].map(n=><option key={n} value={n}>{n} из 5</option>)}
            </select>
          </label>
          <button type="button" disabled={busy||!progress||!satisfaction} onClick={()=>void reportOutcome()}>{outcomePending?"Повторить отправку отклика":"Сохранить мой отклик"}</button>
          </>:null}
          {outcomeStatus ? <p role="status">{outcomeStatus}</p> : null}
          <p><a href="/personal#personal-history">Посмотреть завершённую консультацию в личном кабинете</a></p>
        </div>
      ) : null}
    </section>
  );
}
