import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {Platform,Pressable,Text,TextInput,View} from "react-native";
import NativeConsultationCheckout from "./native-consultation-checkout.tsx";
import type {Hold} from "../../../packages/contracts/src/client-waitlist.ts";
import NativeReservationWithdrawal from "./native-reservation-withdrawal.tsx";
import NativeBookingServiceReport from "./native-booking-service-report.tsx";
import {bookingReportEligible} from "../../../packages/contracts/src/booking-service-report.ts";
import NativeConsultationAccess from "./native-consultation-access.tsx";
import type {MediaObservation} from "./diagnostics-center.ts";
import ClientWaitlistPanel from "./client-waitlist-panel.tsx";
import NativeConsultationPackagePreparation from "./native-consultation-package-preparation.tsx";
import NativeReschedulePanel from "./native-reschedule-panel.tsx";
import ClientDeletionRequest from "./client-deletion-request.tsx";
import NativeConsultationCheckoutReadinessPanel from "./native-consultation-checkout-readiness-panel.tsx";
import NativeSpecialistFinanceHistoryPanel from "./native-specialist-finance-history-panel.tsx";
import NativeBookingNotices from "./native-booking-notices.tsx";
import NativeConsultationPurchaseHistory from "./native-consultation-purchase-history.tsx";
import NativeAcademyPersonalPurchases from "./native-academy-personal-purchases.tsx";
import NativePurchasedEntitlementsPanel from "./native-purchased-entitlements-panel.tsx";
import {readPersonalSessionJSON,readPersonalBookingScope,readPersonalUpcomingPage,readPersonalUpcomingBooking,readPersonalRequestPage,readPersonalHistoryPage,readPersonalUpcomingFirstPageSelection,resolvePersonalUpcomingFocus} from "./client-personal-session.ts";
import {PersonalMutationError,saveConfirmedPersonalPreferences,recordConfirmedPersonalCheckIn} from "../../../packages/contracts/src/client-personal-mutations.ts";
import {
  parseClientPersonalView,personalDateTime,personalBookingLabel,consultationPurchaseSummary,personalProgressLabel,personalConsultationMayOpen,reconcilePersonalPreferences,reconcilePersonalAppointment,reconcilePersonalCheckIn,personalBookingScope,mergeUpcomingPage,mergeUpcomingExact,mergeRequestPage,mergeHistoryPage,
  type ClientPersonalCheckInInput,
  type ClientPersonalView,type ClientPersonalPreferences,type ClientUpcomingPage,
} from "../../../packages/contracts/src/client-personal.ts";

// Server-owned data only, never persisted on the device or sent to telemetry.
export default function ClientPersonalPanel({baseURL,consultationEnabled=true,sessionCookie,onMediaObservation,initialFocus}:{baseURL:string;consultationEnabled?:boolean;sessionCookie?:string;onMediaObservation?:(value:MediaObservation|null)=>void;initialFocus?:{identity:string;bookingID:string}|null}) {
  const [resumeHold,setResumeHold]=useState<Hold|null>(null);
  const [selectedBooking,setSelectedBooking]=useState<string|null>(null);
  const [selectedPurchaseBooking,setSelectedPurchaseBooking]=useState<string|null>(null);
  const selectPurchaseBooking=useCallback((id:string|null)=>{if(id)setSelectedBooking(null);setSelectedPurchaseBooking(id);},[]);
  const [view,setView]=useState<ClientPersonalView|null>(null);
  const [status,setStatus]=useState<"loading"|"ready"|"auth"|"error">("loading");
  const [message,setMessage]=useState("");
  const [editing,setEditing]=useState<ClientPersonalPreferences|null>(null);
  const [busy,setBusy]=useState(false);
  const [ratings,setRatings]=useState<Record<string,number|undefined>>({});
  const [paging,setPaging]=useState(false),[upcomingChecked,setUpcomingChecked]=useState(false),[requestsChecked,setRequestsChecked]=useState(false);
  const epoch=useRef(0);
  const scopeRead=useRef<{epoch:number;promise:Promise<ClientPersonalView>}|null>(null);
  const pagingInFlight=useRef(false);
  const mutationInFlight=useRef(false);
  const load=useCallback(async(focusBooking?:string,expectedIdentity?:string)=>{
    const generation=++epoch.current;
    pagingInFlight.current=false;
    mutationInFlight.current=false;
    setPaging(false);setUpcomingChecked(false);setRequestsChecked(false);setBusy(false);
    setStatus("loading");setRatings({});setResumeHold(null);setSelectedBooking(null);setSelectedPurchaseBooking(null);setView(null);setEditing(null);setMessage("");
    try{
      const response=await readPersonalSessionJSON({baseURL,sessionCookie},"/v1/client/personal",{},()=>generation===epoch.current);
      if(generation!==epoch.current)return;
      if(response.status===401||response.status===403){setStatus("auth");return;}
      if(!response.ok)throw new Error("Данные кабинета пока недоступны.");
      const value=parseClientPersonalView(response.value);
      if(generation!==epoch.current)return;
      let resolved=value;
      if(focusBooking&&expectedIdentity!==undefined&&value.identity_id!==expectedIdentity){
        setMessage("Аккаунт изменился. Откройте нужную запись из актуального кабинета.");
      }else if(focusBooking){
        try{
          const focus=await resolvePersonalUpcomingFocus({baseURL,sessionCookie},value,focusBooking,()=>generation===epoch.current);
          if(generation!==epoch.current)return;
          resolved=focus.view;
          if(focus.item&&personalConsultationMayOpen(focus.item,false))setSelectedBooking(focusBooking);
          else setMessage("Запись не найдена среди подтверждённых предстоящих консультаций.");
        }catch(e){
          if(generation!==epoch.current)return;
          if((e as {status?:number})?.status===403){setStatus("auth");return;}
          setMessage("Не удалось подтвердить выбранную запись. Обновите список.");
        }
      }
      setView(resolved);setEditing(resolved.preferences);setStatus("ready");
    }catch{
      if(generation!==epoch.current)return;
      setMessage("Не получилось получить историю с сервера.");setStatus("error");
    }
  },[baseURL,sessionCookie]);
  useLayoutEffect(()=>{void load(initialFocus?.bookingID,initialFocus?.identity);return()=>{epoch.current++;};},[load,initialFocus]);
  const revokeSession=useCallback(()=>{epoch.current++;setRatings({});setResumeHold(null);setSelectedBooking(null);setSelectedPurchaseBooking(null);setView(null);setEditing(null);setStatus("auth");},[]);
  const revalidateBookingScope=async(bookingID:string)=>{
    const generation=epoch.current,identity=view?.identity_id;
    if(!identity)return;
    let read=scopeRead.current;
    if(!read||read.epoch!==generation){
      read={epoch:generation,promise:readPersonalBookingScope({baseURL,sessionCookie},()=>generation===epoch.current)};scopeRead.current=read;
    }
    const clear=(auth:boolean)=>{epoch.current++;setSelectedBooking(null);setSelectedPurchaseBooking(null);setView(null);setEditing(null);setStatus(auth?"auth":"error");if(!auth)setMessage("Не удалось подтвердить актуальный личный кабинет.");};
    try{
      const fresh=await read.promise;
      if(generation!==epoch.current)return;
      let scope=personalBookingScope(fresh,identity,bookingID);
      if(scope==="SESSION_CHANGED"){clear(true);return;}
      if(scope==="NEEDS_EXACT"){
        const exact=await readPersonalUpcomingBooking({baseURL,sessionCookie},identity,bookingID,()=>generation===epoch.current);
        if(generation!==epoch.current)return;
        if(exact){setView(previous=>previous?.identity_id===identity?mergeUpcomingExact(previous,exact):previous);return;}
        scope="BOOKING_REMOVED";
      }
      if(scope==="BOOKING_REMOVED"){
        setSelectedBooking(previous=>previous===bookingID?null:previous);
        setView(previous=>previous?.identity_id===identity?{...previous,upcoming:previous.upcoming.filter(x=>x.booking_id!==bookingID)}:previous);
      }
    }catch(cause){if(generation===epoch.current)clear((cause as {status?:number})?.status===403||cause instanceof Error&&cause.message==="PERSONAL_SCOPE_SESSION_LOST");}
    finally{if(scopeRead.current===read)scopeRead.current=null;}
  };
  const loadMoreUpcoming=async()=>{
    if(status!=="ready"||busy||paging||pagingInFlight.current||!view)return;
    const generation=epoch.current,identity=view.identity_id,cursor=view.next_upcoming_cursor??"";
    const current=()=>generation===epoch.current;
    pagingInFlight.current=true;setPaging(true);setMessage("");
    const applyFirstPage=async(page:ClientUpcomingPage)=>{
      const selection=await readPersonalUpcomingFirstPageSelection({baseURL,sessionCookie},view,page,selectedBooking,current);
      if(!current())return;
      if(selection&&!selection.item)setSelectedBooking(previous=>previous===selection.bookingID?null:previous);
      setUpcomingChecked(true);
      setView(previous=>{
        if(previous?.identity_id!==identity)return previous;
        const reset=mergeUpcomingPage(previous,page,"");
        return selection?.item?mergeUpcomingExact(reset,selection.item):reset;
      });
    };
    try{
      const page=await readPersonalUpcomingPage({baseURL,sessionCookie},identity,cursor,current);
      if(!current())return;
      if(!cursor){await applyFirstPage(page);return;}
      setUpcomingChecked(true);
      setView(previous=>previous?.identity_id===identity?mergeUpcomingPage(previous,page,cursor):previous);
    }catch(e){
      if(!current())return;
      if((e as {status?:number})?.status===403){revokeSession();return;}
      if((e as {status?:number})?.status===409){
        try{
          const fresh=await readPersonalUpcomingPage({baseURL,sessionCookie},identity,"",current);
          if(!current())return;
          await applyFirstPage(fresh);
          if(current())setMessage("Предстоящие записи изменились. Список обновлён с начала.");
        }catch(cause){if(current()){if((cause as {status?:number})?.status===403)revokeSession();else setMessage("Не удалось обновить предстоящие записи.");}}
        return;
      }
      setMessage("Не удалось подтвердить следующую страницу предстоящих записей.");
    }finally{if(current()){pagingInFlight.current=false;setPaging(false);}}
  };
  const loadMoreRequests=async()=>{
    if(status!=="ready"||!view||busy||paging||pagingInFlight.current)return;
    pagingInFlight.current=true;const generation=epoch.current,identity=view.identity_id,cursor=view.next_request_cursor??"",current=()=>generation===epoch.current;
    setPaging(true);setMessage("");
    const apply=(page:Awaited<ReturnType<typeof readPersonalRequestPage>>,after:string)=>{
     const merged=mergeRequestPage(view,page,after);if(!current())return;setRequestsChecked(true);setView(previous=>previous?.identity_id===identity?{...previous,requests:merged.requests,next_request_cursor:merged.next_request_cursor}:previous);
    };
    try{const page=await readPersonalRequestPage({baseURL,sessionCookie},identity,cursor,current);if(current())apply(page,cursor);}
    catch(e){
     if(!current())return;
     if((e as {status?:number})?.status===403){revokeSession();return;}
     if((e as {status?:number})?.status===409){try{const fresh=await readPersonalRequestPage({baseURL,sessionCookie},identity,"",current);if(current()){apply(fresh,"");setMessage("Запросы изменились. Список обновлён с начала.");}}catch(cause){if(current()){if((cause as {status?:number})?.status===403)revokeSession();else setMessage("Не удалось обновить запросы.");}}return;}
     setMessage("Не удалось подтвердить следующую страницу запросов.");
    }finally{if(current()){pagingInFlight.current=false;setPaging(false);}}
  };
  const loadMore=async()=>{
    if(status!=="ready"||busy||paging||pagingInFlight.current||!view?.next_history_cursor)return;
    pagingInFlight.current=true;
    const generation=epoch.current,identity=view.identity_id,cursor=view.next_history_cursor,current=()=>generation===epoch.current;
    const session={baseURL,sessionCookie};setPaging(true);setMessage("");
    try{
      const page=await readPersonalHistoryPage(session,identity,cursor,current);
      if(!current())return;const merged=mergeHistoryPage(view,page,cursor);
      setView(previous=>previous?.identity_id===identity&&previous.next_history_cursor===cursor?
        {...previous,history:[...previous.history,...page.history],next_history_cursor:merged.next_history_cursor}:previous);
    }catch(e){
      if(!current())return;
      if((e as {status?:number})?.status===403){revokeSession();return;}
      if((e as {status?:number})?.status===409){
        try{const fresh=await readPersonalHistoryPage(session,identity,"",current);if(current()){
          setView(previous=>previous?.identity_id===identity?{...previous,history:fresh.history,next_history_cursor:fresh.next_history_cursor}:previous);
          setMessage("История изменилась. Список обновлён с начала.");}}
        catch(cause){if(current()){if((cause as {status?:number})?.status===403)revokeSession();else setMessage("Не удалось обновить историю.");}}return;
      }
      setMessage("Не удалось загрузить следующую страницу истории.");
    }finally{if(current()){pagingInFlight.current=false;setPaging(false);}}
  };
  const save=async()=>{
    if(status!=="ready"||!view||!editing||busy||pagingInFlight.current||mutationInFlight.current)return;
    mutationInFlight.current=true;
    const generation=epoch.current,identity=view.identity_id;
    setBusy(true);setMessage("");
    try{
      const actual=await saveConfirmedPersonalPreferences((path,init)=>readPersonalSessionJSON({baseURL,sessionCookie},path,init,()=>generation===epoch.current),identity,view.preferences,editing);
      if(generation!==epoch.current)return;
      setView(previous=>previous?reconcilePersonalPreferences(previous,identity,actual):previous);
      setEditing(actual);
      setMessage("Ваше имя подтверждено сервером.");
    }catch(cause){if(generation===epoch.current){
      if(cause instanceof PersonalMutationError&&(cause.reason==="SESSION"||cause.reason==="STALE")){await load();setMessage("Аккаунт или настройки изменились. Проверьте актуальные данные.");}
      else setMessage("Не удалось подтвердить сохранение. Обновите кабинет перед повтором.");
    }}
    finally{if(generation===epoch.current){mutationInFlight.current=false;setBusy(false);}}
  };
  const checkIn=async(bookingID:string,progress:ClientPersonalCheckInInput["progress_code"])=>{
    if(status!=="ready"||!view||busy||pagingInFlight.current||mutationInFlight.current)return;
    mutationInFlight.current=true;
    const generation=epoch.current,identity=view.identity_id,rating=ratings[bookingID];
    setBusy(true);setMessage("");
    try{
      const receipt=await recordConfirmedPersonalCheckIn((path,init)=>readPersonalSessionJSON({baseURL,sessionCookie},path,init,()=>generation===epoch.current),identity,{booking_id:bookingID,progress_code:progress,...(rating===undefined?{}:{match_satisfaction:rating})});
      if(generation!==epoch.current)return;
      setView(previous=>previous?reconcilePersonalCheckIn(previous,identity,receipt):previous);
      setMessage("Ваша оценка подтверждена сервером.");
    }catch(cause){if(generation===epoch.current){
      if(cause instanceof PersonalMutationError&&(cause.reason==="SESSION"||cause.reason==="STALE")){await load();setMessage("Данные изменились. Проверьте актуальный ответ.");}
      else setMessage("Не удалось подтвердить сохранение. Обновите кабинет перед повтором.");
    }}
    finally{if(generation===epoch.current){mutationInFlight.current=false;setBusy(false);}}
  };
  return <View style={{gap:10,padding:14,borderWidth:1,borderColor:"#cbd5cf",borderRadius:14}} accessibilityLabel="Личный кабинет клиента">
    <Text style={{fontWeight:"700",fontSize:20}}>Мой кабинет</Text>
    {status==="loading"?<Text accessibilityRole="summary">Загружаем данные с сервера…</Text>:null}
    {status==="auth"?<Text accessibilityRole="alert">После оформления первого запроса здесь появятся ваши записи. Войдите в сессию APGIC.</Text>:null}
    {status==="error"?<Text accessibilityRole="alert">{message}</Text>:null}
    {view?<><Text>Предстоящие записи: {view.upcoming.length}</Text>
      {view.upcoming.map(x=><View key={x.booking_id} style={{paddingVertical:7}}>
        <Text>{x.specialist_name}</Text><Text>Начало: {personalDateTime(x.starts_at,view.preferences.time_zone)}</Text><Text>Окончание: {personalDateTime(x.ends_at,view.preferences.time_zone)}</Text>
        <Text>{personalBookingLabel[x.state]}</Text>
        {x.consultation_purchase?consultationPurchaseSummary(x.consultation_purchase).map(line=><Text key={line}>{line}</Text>):null}
        {bookingReportEligible(x.state)?<NativeBookingServiceReport key={view.identity_id+":"+x.booking_id+":report"} baseURL={baseURL} sessionCookie={sessionCookie} bookingID={x.booking_id}/>:null}
        {personalConsultationMayOpen(x,false)?
          <Pressable accessibilityRole="button" disabled={!consultationEnabled||paging} onPress={()=>{setSelectedPurchaseBooking(null);setSelectedBooking(x.booking_id);}}
            style={{padding:12,minHeight:48,borderWidth:1,borderRadius:8}}><Text>Открыть консультацию</Text></Pressable>:null}
        {selectedBooking===x.booking_id&&personalConsultationMayOpen(x,false)?<NativeConsultationAccess key={view.identity_id+":"+x.booking_id} baseURL={baseURL} sessionCookie={sessionCookie} enabled={consultationEnabled} ownedBookingID={x.booking_id} parentReportAvailable onClose={()=>setSelectedBooking(null)} onMediaObservation={onMediaObservation}/>:null}
        {x.state==="CONFIRMED"&&Date.parse(x.starts_at)>Date.now()?<NativeReschedulePanel expectedIdentity={view.identity_id} baseURL={baseURL} sessionCookie={sessionCookie} bookingID={x.booking_id} labelContext={x.specialist_name} startsAt={x.starts_at} endsAt={x.ends_at} onChanged={appointment=>{if(appointment.state==="CONFIRMED")setView(previous=>previous?reconcilePersonalAppointment(previous,appointment):previous);else void load();}} onUnavailable={bookingID=>void revalidateBookingScope(bookingID)} onSessionLost={()=>{epoch.current++;setSelectedBooking(null);setSelectedPurchaseBooking(null);setView(null);setEditing(null);setStatus("auth");}}/>:null}
      </View>)}
      <NativeReservationWithdrawal expectedIdentity={view.identity_id} key={view.identity_id+":reservations"} baseURL={baseURL} sessionCookie={sessionCookie} onChanged={r=>{setResumeHold(null);if(r.booking_materialized)void load()}} onResume={r=>setResumeHold({id:r.hold_id,booking_id:r.booking_id,booking_state:r.state,expires_at:r.expires_at})}/>
      {resumeHold?<View style={{gap:8}}><NativeConsultationCheckout key={view.identity_id+":"+resumeHold.id} baseURL={baseURL} sessionCookie={sessionCookie} hold={resumeHold} onConfirmed={consultationEnabled?()=>void load(resumeHold.booking_id,view.identity_id):undefined} onSessionLost={revokeSession}/><Pressable accessibilityRole="button" onPress={()=>setResumeHold(null)}><Text>Закрыть оформление</Text></Pressable></View>:null}
      {(view.next_upcoming_cursor||(!upcomingChecked&&view.upcoming.length>=30))?<Pressable accessibilityRole="button" disabled={busy||paging} onPress={()=>void loadMoreUpcoming()}><Text>{paging?"Загружаем…":view.next_upcoming_cursor?"Показать следующие записи":"Проверить все предстоящие записи"}</Text></Pressable>:null}
      <ClientWaitlistPanel key={`client-waitlist:${view.identity_id}`} identity={view.identity_id} baseURL={baseURL} sessionCookie={sessionCookie} bookings={view.upcoming} onSessionLost={()=>{epoch.current++;setSelectedBooking(null);setSelectedPurchaseBooking(null);setView(null);setEditing(null);setStatus("auth");}} onChanged={bookingID=>void load(bookingID)}/>
      <Text style={{fontWeight:"700"}}>История встреч</Text>
      {view.history.map(x=><View key={x.booking_id} style={{paddingVertical:7}}>
        <Text>{x.specialist_name} · {personalBookingLabel[x.state]}</Text>
        <Text>Начало: {personalDateTime(x.starts_at,view.preferences.time_zone)}</Text><Text>Окончание: {personalDateTime(x.ends_at,view.preferences.time_zone)}</Text>
        {x.consultation_purchase?consultationPurchaseSummary(x.consultation_purchase).map(line=><Text key={line}>{line}</Text>):null}
        {bookingReportEligible(x.state)?<NativeBookingServiceReport key={view.identity_id+":"+x.booking_id+":report"} baseURL={baseURL} sessionCookie={sessionCookie} bookingID={x.booking_id}/>:null}
        {x.client_progress?<Text>{personalProgressLabel[x.client_progress]}{x.match_satisfaction?` · Контакт со специалистом: ${x.match_satisfaction} из 5`:""}</Text>:null}
        {personalConsultationMayOpen(x,true)?<Pressable accessibilityRole="button" disabled={!consultationEnabled} onPress={()=>{setSelectedPurchaseBooking(null);setSelectedBooking(x.booking_id);}} style={{padding:12,minHeight:48,borderWidth:1,borderRadius:8}}><Text>Отклик о завершённой консультации</Text></Pressable>:null}
        {selectedBooking===x.booking_id&&personalConsultationMayOpen(x,true)?<NativeConsultationAccess key={view.identity_id+":"+x.booking_id} baseURL={baseURL} sessionCookie={sessionCookie} enabled={consultationEnabled} ownedBookingID={x.booking_id} parentReportAvailable reviewOnly onClose={()=>setSelectedBooking(null)} onMediaObservation={onMediaObservation}/>:null}
        {x.consultation_state==="COMPLETED"&&!x.client_progress?
          <View style={{gap:8,paddingVertical:8}}>
            <Text>Как вы сейчас себя чувствуете? Это не медицинский вывод.</Text>
            <Text>Насколько подошёл специалист (необязательно)</Text>
            <View style={{flexDirection:"row",flexWrap:"wrap",gap:6}}>
              {([undefined,1,2,3,4,5] as const).map(rating=><Pressable key={rating??"none"} accessibilityRole="button"
                accessibilityState={{selected:ratings[x.booking_id]===rating}} disabled={busy||paging}
                onPress={()=>setRatings(previous=>({...previous,[x.booking_id]:rating}))}
                style={{padding:12,minHeight:48,borderWidth:1,borderRadius:8}}>
                <Text>{rating===undefined?"Не оценивать":rating+" из 5"}</Text>
              </Pressable>)}
            </View>
            {(["IMPROVED","UNCHANGED","WORSE","UNSURE"] as const).map(code=>
              <Pressable key={code} accessibilityRole="button" disabled={busy||paging}
                onPress={()=>void checkIn(x.booking_id,code)}
                style={{padding:12,minHeight:48,borderWidth:1,borderRadius:8}}>
                <Text>{personalProgressLabel[code]}</Text>
              </Pressable>)}
          </View>:null}
      </View>)}
      {view.next_history_cursor?<Pressable accessibilityRole="button" disabled={paging||busy}
        onPress={()=>void loadMore()}
        style={{padding:12,minHeight:48,borderWidth:1,borderRadius:8}}>
        <Text>{paging?"Загружаем историю…":"Показать более ранние записи"}</Text>
      </Pressable>:null}
      <View accessibilityLabel="Ваши запросы" style={{gap:6}}>
       <Text accessibilityRole="header" style={{fontWeight:"700"}}>Ваши запросы</Text>
       {view.requests.length===0&&<Text>Ваши запросы появятся здесь после первого обращения.</Text>}
       {view.requests.map(item=><View key={item.id} style={{paddingVertical:6}}>
        <Text>{item.state==="CONFIRMED"?"Подтверждённый запрос":"Черновик запроса"}</Text>
        <Text>{personalDateTime(item.created_at,view.preferences.time_zone)}</Text>
        <Text>{item.topics.length?item.topics.join(" · "):"Темы ещё не подтверждены"}</Text>
       </View>)}
       {(view.next_request_cursor||(!requestsChecked&&view.requests.length>=10))&&<Pressable accessibilityRole="button" disabled={paging||busy} onPress={()=>void loadMoreRequests()} style={{padding:12,minHeight:48,borderWidth:1,borderRadius:8}}><Text>{paging?"Загружаем…":view.next_request_cursor?"Показать более ранние запросы":"Проверить все запросы"}</Text></Pressable>}
      </View>
      <NativeConsultationPackagePreparation key={`consultation-packages-${view.identity_id}`} baseURL={baseURL} sessionCookie={sessionCookie} identity={view.identity_id} zone={view.preferences.time_zone} onSessionLost={revokeSession}/>
      <NativeBookingNotices key={view.identity_id+":booking-notices"} baseURL={baseURL} sessionCookie={sessionCookie} identity={view.identity_id} onSessionLost={revokeSession}/>
      <NativeSpecialistFinanceHistoryPanel key={view.identity_id+":finance"} baseURL={baseURL} sessionCookie={sessionCookie} identity={view.identity_id} onSessionLost={revokeSession}/>
      <NativeConsultationCheckoutReadinessPanel key={view.identity_id+":checkout-readiness"} baseURL={baseURL} sessionCookie={sessionCookie} identity={view.identity_id} onSessionLost={revokeSession}/>
      <View accessibilityLabel="Мои покупки" style={{gap:10}}>
       <Text accessibilityRole="header" style={{fontWeight:"700",fontSize:18}}>Мои покупки</Text>
       <Text>Исходные заказы, подтверждённая оплата и доступ. Подготовленный заказ не означает списание.</Text>
       <NativeConsultationPurchaseHistory key={view.identity_id+":consultation-purchases"} baseURL={baseURL} sessionCookie={sessionCookie} identity={view.identity_id} zone={view.preferences.time_zone} consultationEnabled={consultationEnabled} selected={selectedPurchaseBooking} onSelect={selectPurchaseBooking} onSessionLost={revokeSession} onMediaObservation={onMediaObservation}/>
      <NativeAcademyPersonalPurchases key={view.identity_id+":academy-purchases"} baseURL={baseURL} sessionCookie={sessionCookie} identity={view.identity_id} onSessionLost={revokeSession}/>
      {(["subscriptions","ai-packages","live-event-purchases"] as const).map(kind=><NativePurchasedEntitlementsPanel key={view.identity_id+":"+kind} kind={kind} baseURL={baseURL} sessionCookie={sessionCookie} identity={view.identity_id} onSessionLost={revokeSession}/>)}
      </View>
      <NativePurchasedEntitlementsPanel key={view.identity_id+":free-live-event-registrations"} kind="free-live-event-registrations" baseURL={baseURL} sessionCookie={sessionCookie} identity={view.identity_id} onSessionLost={revokeSession}/>
      <ClientDeletionRequest key={`client-deletion:${view.identity_id}`} baseURL={baseURL} sessionCookie={sessionCookie} source={Platform.OS==="ios"?"IOS":"ANDROID"}/>
      <TextInput accessibilityLabel="Как к вам обращаться" placeholder="Ваше имя"
        maxLength={80} editable={!busy&&!paging} value={editing?.display_name??""}
        onChangeText={value=>setEditing(p=>p?{...p,display_name:value}:p)}
        style={{borderWidth:1,padding:12,borderRadius:8}}/>
      <Pressable accessibilityRole="button" disabled={busy||paging} onPress={()=>void save()} style={{padding:12,borderWidth:1,borderRadius:8,minHeight:48}}>
        <Text>{busy?"Сохраняем…":"Сохранить имя"}</Text>
      </Pressable>
    </>:null}
    {message&&status==="ready"?<Text accessibilityRole="alert">{message}</Text>:null}
    <Pressable accessibilityRole="button" onPress={()=>void load()} style={{padding:12,minHeight:48,borderWidth:1,borderRadius:8}}>
      <Text>Обновить кабинет</Text>
    </Pressable>
  </View>;
}
