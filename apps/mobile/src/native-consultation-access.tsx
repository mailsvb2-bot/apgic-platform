import NativeConsultationTimeline from "./native-consultation-timeline.tsx";
import NativeBookingServiceReport from "./native-booking-service-report.tsx";
import React, {useEffect, useLayoutEffect, useRef, useState} from "react";
import {AppState, Linking, Pressable, Text, TextInput, View} from "react-native";

import type {MediaObservation} from "./diagnostics-center.ts";
import NativeVerifiedSpecialistFeedback from "./native-verified-specialist-feedback.tsx";
import type {BookingClientConfig} from "./mobile-booking-client.ts";
import {
  confirmConsultationReadiness,
  readConsultationReadiness,
  readProviderConsultationResult,
  createNativeConsultationReadOwner,
  openNativeConsultationRoom,
  readClientOutcome,recordClientOutcome,
  type ConsultationReadiness,
  type ConsultationResult,
} from "./consultation-journey-client.ts";

import {createConsultationViewAuthority,consultationMayRequestRoom,consultationOwnReadinessConfirmed,consultationReadinessMessage,confirmConsultationReadinessWithReadback,consultationJoinMustRenewKey,validConsultationBookingID,consultationMayReportOutcome,prepareConsultationOutcome,submitVerifiedConsultationOutcome,type ConsultationOutcome,type ConsultationOutcomeDraft} from "../../../packages/contracts/src/consultation-access.ts";
// The idempotency key is a correlation reference, NOT an authorization
// credential. Permission and expiry are checked on every APGIC request.
// Use a process-scoped monotonic sequence plus wall-clock label to avoid
// hard dependencies on uninstalled React Native crypto polyfills.
let nativeJoinSequence = 0;
function createNativeJoinKey(bookingID: string, role: "CLIENT" | "SPECIALIST"): string {
  nativeJoinSequence += 1;
  return `native-room-join:${bookingID}:${role}:${Date.now().toString(36)}:${nativeJoinSequence}`;
}

type Props = {
  baseURL: string;
  sessionCookie?: string;
  enabled: boolean;
  navigationVerified?: boolean;
  onMediaObservation?: (value: MediaObservation | null) => void;
  ownedBookingID?: string;
  expectedRole?: "CLIENT"|"SPECIALIST";
  expectedIdentity?:string;
  onAccessLost?:()=>void;
  reviewOnly?: boolean;
  parentReportAvailable?: boolean;
  onClose?: () => void;
};

/**
 * iOS/Android user journey through APGIC-owned authorization to a replaceable
 * HTTPS media room. It does not fake device/media presence or business state.
 * LiveKit, SFU/TURN, reconnection and track events are owned by the provider
 * browser session and its signed webhook, not the React Native component.
 */
export default function NativeConsultationAccess({baseURL, sessionCookie, enabled, navigationVerified=true, onMediaObservation, ownedBookingID, expectedRole="CLIENT", expectedIdentity, onAccessLost, reviewOnly=false, parentReportAvailable=false, onClose}: Props) {
  const [inputID, setInputID] = useState("");
  const [manualBookingID, setBookingID] = useState("");
  const bookingID=ownedBookingID??manualBookingID;
  const [readiness, setReadiness] = useState<ConsultationReadiness | null>(null);
  const [verified, setVerified] = useState<ConsultationResult | null>(null);
  const [busy, setBusy] = useState(false);
  const [foregroundReady,setForegroundReady]=useState(false),foregroundRead=useRef(false);
  const reader=useRef<ReturnType<typeof createNativeConsultationReadOwner>|null>(null);
  const setForegroundProof=(value:boolean)=>{foregroundRead.current=value;setForegroundReady(value);};
  const [status, setStatus] = useState("");
  const [outcome,setOutcome]=useState<ConsultationOutcome|null>(null);
  const [outcomeRead,setOutcomeRead]=useState<"loading"|"ready"|"error">("loading");
  const [outcomeRevision,setOutcomeRevision]=useState(0);
  const [outcomeStatus,setOutcomeStatus]=useState("");
  const [formOpen,setFormOpen]=useState(false);
  const [progress,setProgress]=useState<number|null>(null);
  const [satisfaction,setSatisfaction]=useState<number|null>(null);
  const [outcomePending,setOutcomePending]=useState(false);
  const pendingFeedback=useRef<ConsultationOutcomeDraft|null>(null);
  const pendingKey = useRef<string | null>(null);
  const authority = useRef(createConsultationViewAuthority()).current;
  const locked = useRef(false);
  const pendingReady=useRef<ConsultationReadiness["role"]|null>(null);
  useLayoutEffect(() => {
    authority.invalidate(); locked.current = false; pendingReady.current=null;setForegroundProof(false);
    setBusy(false);setReadiness(null);setVerified(null);setOutcome(null);setFormOpen(false);setOutcomeStatus("");
    pendingFeedback.current=null;setOutcomePending(false);setProgress(null);setSatisfaction(null);setOutcomeRead("loading");
    return () => authority.invalidate();
  // Review-only is a presentation/action gate for the same booking; do not
  // discard a pending outcome when the canonical booking becomes completed.
  }, [authority, bookingID, baseURL, sessionCookie, enabled,expectedRole,expectedIdentity]);
  const config: BookingClientConfig&{expectedIdentity?:string} = {baseURL, sessionCookie,expectedIdentity};

  useEffect(() => {
    onMediaObservation?.(null);
    setReadiness(null);
    setVerified(null);
    setStatus("");
    pendingKey.current = null;
    if (!bookingID || !enabled) return;
    setForegroundProof(false);
    const coordinator=createNativeConsultationReadOwner({foreground:AppState.currentState==="active",mutationBusy:()=>locked.current,
      stale:()=>{setForegroundProof(false);onMediaObservation?.(null);},
      read:async(visible)=>{
        const owned=authority.capture(),current=()=>visible()&&owned();
        try {
          const ready = await readConsultationReadiness(config, bookingID);
          if (!current()) return;
          if (ownedBookingID && ready.role !== expectedRole) throw new Error("CONSULT_NOT_FOUND");
          setReadiness(ready);
          setStatus(previous=>previous==="Не удалось проверить запись. Повторите запрос."?"":previous);
          if(pendingReady.current&&consultationOwnReadinessConfirmed(ready,pendingReady.current)){pendingReady.current=null;setStatus(consultationReadinessMessage(ready));}
          // Provider result is independent of booking state and may be absent
          // until a room has been provisioned; never invent completion.
          try {
            const observedAt=Date.now(),result=await readProviderConsultationResult(config,bookingID);
            if(current()){setVerified(result);onMediaObservation?.({state:result.state,observedAt});setForegroundProof(true);}
          } catch(error) {
            if(current()){
              setVerified(null);onMediaObservation?.(null);
              const denied=error instanceof Error&&(error.message==="CONSULT_SESSION_REQUIRED"||(expectedIdentity&&error.message==="CONSULT_NOT_FOUND"));
              if(denied){setForegroundProof(false);setReadiness(null);setStatus("Доступ к записи больше не подтверждён.");if(ownedBookingID)onAccessLost?.();}
              else setForegroundProof(true);
            }
          }
        } catch(error) {
          if(current()){
            setForegroundProof(false);onMediaObservation?.(null);setReadiness(null);setVerified(null);
            if(ownedBookingID&&error instanceof Error&&["CONSULT_NOT_FOUND","CONSULT_SESSION_REQUIRED"].includes(error.message))onAccessLost?.();
            setStatus(error instanceof Error&&error.message==="CONSULT_SESSION_REQUIRED"?"Сначала войдите в APGIC как участник записи.":"Не удалось проверить запись. Повторите запрос.");
          }
        }
      }});
    reader.current=coordinator;coordinator.request();
    const timer=setInterval(()=>coordinator.request(),12000);
    const subscription=AppState.addEventListener("change",state=>coordinator.foreground(state==="active"));
    return()=>{coordinator.dispose();if(reader.current===coordinator)reader.current=null;clearInterval(timer);subscription.remove();onMediaObservation?.(null);};
    // Cookie config is owned by the caller's canonical logged-in session.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [bookingID, baseURL, sessionCookie, enabled, onMediaObservation, ownedBookingID,expectedRole,expectedIdentity]);

  function openBooking() {
    const id = inputID.trim();
    if (!validConsultationBookingID(id)) {
      setStatus("Введите корректный идентификатор подтверждённой записи.");
      return;
    }
    if (id !== bookingID) { authority.invalidate(); onMediaObservation?.(null); setReadiness(null); setVerified(null); }
    setStatus("");
    setBookingID(id);
  }

  const canReport=enabled&&consultationMayReportOutcome(readiness,verified,bookingID);
  useEffect(()=>{
    if(!canReport){setOutcome(null);setFormOpen(false);setOutcomeRead("loading");pendingFeedback.current=null;setOutcomePending(false);return;}
    let active=true;const current=authority.capture();setOutcomeRead("loading");setFormOpen(false);
    void readClientOutcome(config,bookingID).then(value=>{if(active&&current()){setOutcome(value);setOutcomeRead("ready");setFormOpen(value===null);}})
      .catch(()=>{if(active&&current()){setOutcome(null);setOutcomeRead("error");}});
    return()=>{active=false;};
  },[canReport,bookingID,baseURL,sessionCookie,authority,outcomeRevision]);

  async function reportOutcome(){
    if(!navigationVerified||!foregroundRead.current||AppState.currentState!=="active"||locked.current||!canReport||outcomeRead!=="ready"||!formOpen||progress===null||satisfaction===null)return;
    authority.invalidate();const current=authority.capture();locked.current=true;setBusy(true);setOutcomeStatus("");
    try{
      const draft=pendingFeedback.current??prepareConsultationOutcome(bookingID,progress,satisfaction,outcome);
      pendingFeedback.current=draft;setOutcomePending(true);
      const saved=await submitVerifiedConsultationOutcome(bookingID,draft,current,signal=>readConsultationReadiness(config,bookingID,undefined,signal),signal=>readProviderConsultationResult(config,bookingID,undefined,signal),
        (value,signal)=>recordClientOutcome(config,bookingID,value.progress,value.match_satisfaction,value.idempotency_key,undefined,signal));
      if(!current()||!saved)return;
      setOutcome(saved);pendingFeedback.current=null;setOutcomePending(false);setFormOpen(false);setProgress(null);setSatisfaction(null);setOutcomeStatus("Ваш отклик сохранён.");
    }catch(error){if(current()){
      if(error instanceof Error&&["CONSULT_ACCESS_CHANGED","CONSULT_SESSION_REQUIRED","CONSULT_NOT_FOUND"].includes(error.message)){setReadiness(null);setVerified(null);setOutcome(null);setStatus("Доступ к завершённой консультации больше не подтверждён.");}
      setOutcomeStatus("Сохранение не подтверждено. Повторите отправку той же оценки.");
    }}finally{if(current()){locked.current=false;setBusy(false);reader.current?.request();}}
  }

  async function becomeReady() {
    if (!navigationVerified||!foregroundRead.current||AppState.currentState!=="active"||reviewOnly||!bookingID || !enabled || locked.current || !readiness) return;
    const role=readiness.role;pendingReady.current=null;
    authority.invalidate();
    const current = authority.capture();
    locked.current = true; setBusy(true); setStatus("");
    try {
      const value=await confirmConsultationReadinessWithReadback(bookingID,role,current,()=>confirmConsultationReadiness(config,bookingID),()=>readConsultationReadiness(config,bookingID),()=>{pendingReady.current=role;});
      if (!current()||!value) return;
      pendingReady.current=null;setReadiness(value);
      setStatus(consultationReadinessMessage(value));
    } catch (error) {
      if (current()) { setReadiness(null); setVerified(null); setStatus("Готовность не подтверждена. Проверьте статус и время записи."); if(ownedBookingID&&error instanceof Error&&["CONSULT_SESSION_REQUIRED","CONSULT_NOT_FOUND","CONSULT_ACCESS_CHANGED"].includes(error.message))onAccessLost?.(); }
    } finally {
      if (current()) { locked.current = false; setBusy(false); reader.current?.request(); }
    }
  }

  async function join() {
    if (!navigationVerified||!foregroundRead.current||AppState.currentState!=="active"||reviewOnly||!bookingID || !enabled || locked.current || !consultationMayRequestRoom(readiness) || !readiness ||
      verified?.state === "COMPLETED" || verified?.state === "TECHNICAL_FAILURE") return;
    authority.invalidate();
    const current = authority.capture();
    locked.current = true; setBusy(true); setStatus("");
    pendingReady.current=null;
    try {
      const key = pendingKey.current ?? createNativeJoinKey(bookingID, readiness.role);
      pendingKey.current = key;
      const fresh = await openNativeConsultationRoom(config, bookingID, readiness.role, key, current,
        uri=>Linking.openURL(uri),()=>{pendingKey.current=null;});
      if (!current() || !fresh) return;
      setReadiness(fresh);
      setStatus("Комната открыта. Подключение и завершение подтвердит медиапровайдер.");
    } catch (error) {
      if (current()) {
        if(consultationJoinMustRenewKey(error)){
          pendingKey.current=null;
          setStatus("Доступ к комнате изменился. Повторите вход с новой проверкой записи. Повторная оплата не нужна.");
        }else{
          if(error instanceof Error && ["CONSULT_ACCESS_CHANGED","CONSULT_SESSION_REQUIRED","CONSULT_NOT_FOUND"].includes(error.message)){setReadiness(null);setVerified(null);onMediaObservation?.(null);if(ownedBookingID)onAccessLost?.();}
          setStatus("Комната недоступна или токен не выдан. Повторная оплата не требуется.");
        }
      }
    } finally {
      if (current()) { locked.current = false; setBusy(false); reader.current?.request(); }
    }
  }

  const ended = verified?.state === "COMPLETED" &&
    typeof verified.completion_evidence_ref === "string" &&
    verified.completion_evidence_ref.length > 0;
  const terminal = ended || verified?.state === "TECHNICAL_FAILURE" ||
    readiness?.booking_state === "CANCELLED" || readiness?.booking_state === "NO_SHOW" ||
    readiness?.consultation_state === "TECHNICAL_FAILURE" || readiness?.consultation_state === "COMPLETED";
  const bothReady = Boolean(readiness?.client_ready_at && readiness?.specialist_ready_at);
  return <View accessibilityRole="summary" accessibilityLabel="native-consultation-journey" style={{gap: 12, marginTop: 16}}>
    <Text style={{fontSize: 20, fontWeight: "700"}}>Моя консультация</Text>
    <Text>Подключение происходит по подтверждённой записи и действующему праву доступа. Реальная связь открывается в защищённой комнате медиапровайдера.</Text>
    {!foregroundReady&&readiness?<Text accessibilityRole="alert">Проверяем актуальный статус консультации. Действия будут доступны после проверки.</Text>:null}
    {ownedBookingID ? null : <><TextInput
      accessibilityLabel="Идентификатор моей консультации"
      value={inputID}
      onChangeText={setInputID}
      placeholder="Идентификатор записи (UUID)"
      autoCapitalize="none"
      autoCorrect={false}
      style={{borderWidth: 1, borderRadius: 8, padding: 12}}
    />
    <Pressable accessibilityRole="button" accessibilityLabel="Проверить мою запись"
      disabled={!enabled || busy} onPress={openBooking}
      style={{padding: 12, borderWidth: 1, borderRadius: 8}}>
      <Text>Проверить запись</Text>
    </Pressable></>}
    {onClose ? <Pressable accessibilityRole="button" onPress={onClose}><Text>Вернуться к записям</Text></Pressable> : null}
    {!enabled ? <Text accessibilityRole="alert">Консультации отключены политикой приложения или требуется обновление.</Text> : null}
    {readiness ? <View style={{gap: 8}}>
      <Text accessibilityLabel="native-consultation-booking-state">Запись: {readiness.booking_state}</Text>
      <Text>Окно готовности: {new Date(readiness.opens_at).toLocaleString("ru-RU")} – {new Date(readiness.closes_at).toLocaleString("ru-RU")}.</Text>
      <Text>Клиент: {readiness.client_ready_at ? "готов" : "ожидается"}; специалист: {readiness.specialist_ready_at ? "готов" : "ожидается"}.</Text>
      {verified ? <Text accessibilityLabel="native-consultation-provider-state">Медиасеанс: {verified.state}</Text> : null}
      {ended ? <Text accessibilityLabel="native-consultation-provider-completed">Медиапровайдер подтвердил завершение. Результат сохранён в APGIC.</Text> : null}
      {(verified?.state === "TECHNICAL_FAILURE"||readiness.consultation_state==="TECHNICAL_FAILURE") ?
        <><Text accessibilityRole="alert">Технический сбой подтверждён. Для переноса или возврата используйте владельца записи; повторная оплата автоматически не требуется. {parentReportAvailable?"Запросите разбор в разделе «Обращение по записи».":""}</Text>{!parentReportAvailable?<NativeBookingServiceReport key={readiness.role+bookingID} baseURL={baseURL} sessionCookie={sessionCookie} bookingID={bookingID} role={readiness.role}/>:null}</> : null}
      {!reviewOnly && !terminal && readiness.booking_state === "CONFIRMED" ? <>
        <Pressable accessibilityRole="button" accessibilityLabel="Я готов к консультации"
          disabled={busy||!navigationVerified||!foregroundReady} onPress={() => void becomeReady()}
          style={{padding: 12, borderWidth: 1, borderRadius: 8}}>
          <Text>Я готов</Text>
        </Pressable>
        <Pressable accessibilityRole="button" accessibilityLabel="Войти в защищённую комнату"
          disabled={busy || !navigationVerified || !foregroundReady || !bothReady} onPress={() => void join()}
          style={{padding: 12, borderWidth: 1, borderRadius: 8}}>
          <Text>Войти в консультацию</Text>
        </Pressable>
        {!bothReady ? <Text>Система ожидает готовность обеих сторон. Данные обновляются автоматически.</Text> : null}
      </> : null}
    </View> : null}
    <NativeConsultationTimeline bookingID={bookingID} enabled={enabled} expectedRole={expectedRole} baseURL={baseURL} sessionCookie={sessionCookie} expectedIdentity={expectedIdentity}/>
    {canReport?<NativeVerifiedSpecialistFeedback key={bookingID} baseURL={baseURL} sessionCookie={sessionCookie} bookingID={bookingID}/>:null}
    {canReport?<View style={{gap:8}} accessibilityLabel="native-consultation-feedback">
      <Text style={{fontWeight:"700"}}>Мой отклик после консультации</Text>
      <Text>Это ваша субъективная оценка, не медицинское подтверждение результата. Аудио и текст беседы не собираются.</Text>
      {outcome?<Text accessibilityLabel="native-consultation-saved-outcome">Последняя оценка: изменение {outcome.progress}; удовлетворённость подбором {outcome.match_satisfaction} из 5.</Text>:null}
      {outcomeRead==="loading"?<Text>Проверяем сохранённый отклик…</Text>:null}
      {outcomeRead==="error"?<><Text accessibilityRole="alert">Не удалось проверить сохранённые оценки.</Text><Pressable accessibilityRole="button" onPress={()=>setOutcomeRevision(v=>v+1)}><Text>Повторить проверку отклика</Text></Pressable></>:null}
      {outcomeRead==="ready"&&outcome&&!formOpen?<Pressable accessibilityRole="button" onPress={()=>{setProgress(null);setSatisfaction(null);setFormOpen(true);setOutcomeStatus("");}}><Text>Добавить новый отклик</Text></Pressable>:null}
      {outcomeRead==="ready"&&formOpen?<>
        <Text>Изменение состояния</Text>
        {([[-2,"Значительно хуже"],[-1,"Хуже"],[0,"Без изменений"],[1,"Лучше"],[2,"Значительно лучше"]] as const).map(([v,label])=><Pressable key={v} accessibilityRole="radio" accessibilityLabel={label} accessibilityState={{checked:progress===v,disabled:busy||outcomePending}} disabled={busy||outcomePending} onPress={()=>setProgress(v)} style={{padding:10,borderWidth:1,borderRadius:6}}><Text>{progress===v?"✓ ":""}{label}</Text></Pressable>)}
        <Text>Насколько подошёл специалист</Text>
        {[1,2,3,4,5].map(v=><Pressable key={v} accessibilityRole="radio" accessibilityLabel={`${v} из 5`} accessibilityState={{checked:satisfaction===v,disabled:busy||outcomePending}} disabled={busy||outcomePending} onPress={()=>setSatisfaction(v)} style={{padding:10,borderWidth:1,borderRadius:6}}><Text>{satisfaction===v?"✓ ":""}{v} из 5</Text></Pressable>)}
        <Pressable accessibilityRole="button" disabled={busy||!navigationVerified||!foregroundReady||progress===null||satisfaction===null} onPress={()=>void reportOutcome()} style={{padding:12,borderWidth:1,borderRadius:8}}><Text>{outcomePending?"Повторить отправку отклика":"Сохранить мой отклик"}</Text></Pressable>
      </>:null}
      {outcomeStatus?<Text accessibilityRole="alert">{outcomeStatus}</Text>:null}
    </View>:null}
    {status ? <Text accessibilityRole="alert" accessibilityLabel="native-consultation-status">{status}</Text> : null}
  </View>;
}
