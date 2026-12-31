import React,{useEffect,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {confirmSpecificWaitlistHold,readSpecificWaitlistHold,validEntries,waitlistStatus,waitlistNoticeText,earlierWaitlistPreference,saveWaitlistPreference,withdrawWaitlistPreference,canRenewExpiredSpecificWaitlist,renewExpiredSpecificWaitlist,defaultSpecificWaitlistDuration,validSpecificWaitlistDuration,type SpecificWaitlistDuration,type Entry} from "../../../packages/contracts/src/client-waitlist.ts";
import WaitlistDurationFields from "./waitlist-duration-fields.tsx";
import NativeConsultationCheckout from "./native-consultation-checkout.tsx";
import {confirmWaitlistTransfer,readOwnedBookingStatus} from "./mobile-booking-client.ts";
import {createConsultationViewAuthority,validConsultationBookingID} from "../../../packages/contracts/src/consultation-access.ts";
import type {ClientPersonalBooking} from "../../../packages/contracts/src/client-personal.ts";

export default function ClientWaitlistPanel({baseURL,sessionCookie,bookings,onSessionLost,onChanged,identity}:{baseURL:string;sessionCookie?:string;identity:string;bookings:ClientPersonalBooking[];onSessionLost:()=>void;onChanged:(bookingID?:string)=>void}){
  const [entries,setEntries]=useState<Entry[]|null>(null);
  const [busy,setBusy]=useState(false);
  const [renewDurations,setRenewDurations]=useState<Record<string,SpecificWaitlistDuration>>({});
  const [error,setError]=useState(""),[notice,setNotice]=useState("");
  const authority=useRef(createConsultationViewAuthority()).current;
  const active=useRef(false);
  const locked=useRef(false);
  useLayoutEffect(()=>{authority.invalidate();active.current=true;locked.current=false;setEntries(null);setBusy(false);setNotice("");setRenewDurations({});return()=>{authority.invalidate();active.current=false;};},[authority,baseURL,sessionCookie,identity]);
  async function request(path:string,method="GET",body?:unknown){
    const current=authority.capture();
    const res=await fetch(new URL(path,baseURL).toString(),{method,credentials:"include",cache:"no-store",headers:{"Content-Type":"application/json","X-Waitlist-Identity":identity,...(sessionCookie?{Cookie:sessionCookie}:{})},...(body===undefined?{}:{body:JSON.stringify(body)})});
    if(!current())throw new Error("WAITLIST_CONTEXT_CHANGED");
    if(res.status===401||res.status===403){if(active.current){setEntries(null);onSessionLost();}throw Object.assign(new Error("Сессия недоступна."),{status:res.status});}
    if(!res.ok)throw Object.assign(new Error("Лист ожидания недоступен."),{status:res.status});
    const value=res.status===204?null:await res.json();
    if(!current())throw new Error("WAITLIST_CONTEXT_CHANGED");
    return value;
  }
  async function reload(){
    const current=authority.capture();
    const value=await request("/v1/client/waitlist");
    if(!validEntries(value,identity))throw new Error("Некорректный ответ листа ожидания.");
    if(active.current&&current())setEntries(value.entries);
  }
  async function run(action:()=>Promise<void>){
    if(locked.current)return;
    locked.current=true;setBusy(true);setError("");setNotice("");const current=authority.capture();
    try{await action();}catch(e){if(active.current&&current()){setEntries(null);if(e instanceof Error&&["BOOKING_SESSION_REQUIRED","ORDER_SESSION_REQUIRED"].includes(e.message)){onSessionLost();return;}setError("Операция не подтверждена. Обновите лист ожидания и проверьте запись.");}}
    finally{if(current()){locked.current=false;if(active.current)setBusy(false);}}
  }
  useEffect(()=>{
    void run(reload);
    const timer=setInterval(()=>{if(AppState.currentState==="active")void run(reload);},60000);
    const subscription=AppState.addEventListener("change",state=>{authority.invalidate();locked.current=false;setEntries(null);setBusy(false);if(state==="active")void run(reload);});
    return ()=>{clearInterval(timer);subscription.remove();};
  },[baseURL,sessionCookie,identity]);
  async function openBooking(bookingID:string){
    if(!validConsultationBookingID(bookingID))throw new Error("Некорректная запись.");
    const current=authority.capture();
    const fresh=await readOwnedBookingStatus({baseURL,sessionCookie},bookingID);
    if(fresh.state!=="CONFIRMED")throw new Error("Запись не подтверждена.");
    if(active.current&&current())onChanged(bookingID);
  }
  const format=(iso:string)=>new Date(iso).toLocaleString("ru-RU");
  const entryLabel=(action:string,e:Entry)=>action+": "+(e.specialist_name??"Выбранная услуга")+" · до "+format(e.request.before);
  return <View style={{gap:8}}>
    <Text accessibilityRole="header" style={{fontWeight:"700"}}>Лист ожидания</Text>
    <Pressable accessibilityRole="button" accessibilityState={{busy,disabled:busy}} disabled={busy} onPress={()=>void run(reload)}><Text>Проверить лист ожидания</Text></Pressable>
    {bookings.filter(b=>b.state==="CONFIRMED"&&Date.parse(b.starts_at)>Date.now()).map(b=><Pressable key={b.booking_id} accessibilityRole="button" accessibilityLabel={"Найти более раннюю консультацию: "+b.specialist_name+" · "+format(b.starts_at)} accessibilityState={{busy,disabled:busy}} disabled={busy} onPress={()=>void run(async()=>{const current=authority.capture();const result=await saveWaitlistPreference(request,earlierWaitlistPreference(b.booking_id,b.starts_at),current,identity);if(active.current&&current())setEntries(result.entries);})}><Text>Найти более раннюю консультацию: {b.specialist_name}</Text></Pressable>)}
    {busy&&<Text accessibilityLiveRegion="polite">Проверяем лист ожидания…</Text>}
    {entries?.length===0?<Text accessibilityLiveRegion="polite">Нет запросов ожидания.</Text>:null}
    {entries?.map(e=><View key={e.request.id} style={{gap:6}}>
      <Text>{e.request.mode==="EARLIER"?"Более ранняя консультация":e.specialist_name??"Выбранный специалист"}</Text>
      <Text>До {new Date(e.request.before).toLocaleString("ru-RU")}</Text>
      {waitlistStatus(e)==="AVAILABLE"?<Text accessibilityLiveRegion="polite">Есть подходящее время.</Text>:null}
      {waitlistNoticeText(e)?<Text>{waitlistNoticeText(e)}</Text>:null}
      {e.request.rescheduled?<View><Text>Перенос выполнен.</Text>{e.request.booking_id&&validConsultationBookingID(e.request.booking_id)?<Pressable accessibilityRole="button" accessibilityState={{busy,disabled:busy}} accessibilityLabel={entryLabel("Открыть перенесённую запись",e)} disabled={busy} onPress={()=>void run(()=>openBooking(e.request.booking_id!))}><Text>Открыть перенесённую запись</Text></Pressable>:null}</View>:e.hold?<View><Text>Резервирование: {e.hold.booking_state}</Text>{e.hold.booking_state==="HELD"||e.hold.booking_state==="PENDING_PAYMENT"?<NativeConsultationCheckout key={e.hold.id} baseURL={baseURL} hold={e.hold} sessionCookie={sessionCookie} onSessionLost={onSessionLost} onConfirmed={()=>void run(()=>openBooking(e.hold!.booking_id))}/>:null}{e.hold.booking_state==="CONFIRMED"?<Pressable accessibilityRole="button" accessibilityState={{busy,disabled:busy}} accessibilityLabel={entryLabel("Открыть запись",e)} disabled={busy} onPress={()=>void run(async()=>{const current=authority.capture();const fresh=await readSpecificWaitlistHold(request,e.request.id,e.hold!,current,identity);if(active.current&&current()){setEntries(fresh.entries);await openBooking(fresh.hold.booking_id);}})}><Text>Открыть запись</Text></Pressable>:null}</View>:waitlistStatus(e)==="EXPIRED"?<Text>Срок ожидания истёк.</Text>:waitlistStatus(e)==="UNAVAILABLE"?<Text>Выбранная услуга сейчас недоступна. Можно прекратить ожидание.</Text>:waitlistStatus(e)!=="AVAILABLE"?<Text>Подходящего времени пока нет.</Text>:e.candidates.map(c=><View key={c.slot.id}>
        <Text>{c.display_name} · {new Date(c.slot.starts_at).toLocaleString("ru-RU")}</Text>
        {e.request.mode==="EARLIER"?<Pressable accessibilityRole="button" accessibilityLabel={"Перенести запись без повторной оплаты: "+c.display_name+" · "+format(c.slot.starts_at)} accessibilityState={{busy,disabled:busy}} disabled={busy} onPress={()=>void run(async()=>{
          if(!e.request.booking_id)throw new Error("Запись отсутствует.");
          const current=authority.capture();
          const result=await confirmWaitlistTransfer({baseURL,sessionCookie},e.request.id,c.slot.id,e.request.booking_id,c.slot.starts_at,undefined,current);
          if(active.current&&current())onChanged(result.booking_id);
        })}><Text>Перенести запись без повторной оплаты</Text></Pressable>:<Pressable accessibilityRole="button" accessibilityLabel={"Принять время · "+(c.price_minor/100).toLocaleString("ru-RU")+" ₽: "+c.display_name+" · "+format(c.slot.starts_at)} accessibilityState={{busy,disabled:busy}} disabled={busy} onPress={()=>void run(async()=>{
          const current=authority.capture();
          const verified=await confirmSpecificWaitlistHold(request,e.request.id,c.slot.id,current,identity);
          if(active.current&&current())setEntries(verified.entries);
        })}><Text>Принять время · {(c.price_minor/100).toLocaleString("ru-RU")} ₽</Text></Pressable>}
      </View>)}
      {canRenewExpiredSpecificWaitlist(e)&&<View style={{gap:4}}><WaitlistDurationFields label={entryLabel("Новый срок ожидания",e)} duration={renewDurations[e.request.id]??defaultSpecificWaitlistDuration} disabled={busy} onChange={value=>setRenewDurations(previous=>({...previous,[e.request.id]:value}))}/><Pressable accessibilityRole="button" accessibilityState={{busy,disabled:busy||!validSpecificWaitlistDuration(renewDurations[e.request.id]??defaultSpecificWaitlistDuration)}} accessibilityLabel={entryLabel("Возобновить ожидание",e)} disabled={busy||!validSpecificWaitlistDuration(renewDurations[e.request.id]??defaultSpecificWaitlistDuration)} onPress={()=>void run(async()=>{
        const current=authority.capture();const result=await renewExpiredSpecificWaitlist(request,e,renewDurations[e.request.id]??defaultSpecificWaitlistDuration,current,identity);
        if(active.current&&current()){setEntries(result.entries);setNotice("Ожидание возобновлено до "+format(result.entry.request.before)+".");}
      })}><Text>Возобновить ожидание</Text></Pressable></View>}
      <Pressable accessibilityRole="button" accessibilityState={{busy,disabled:busy}} accessibilityLabel={entryLabel(e.hold?"Убрать из листа ожидания (запись сохраняется)":"Прекратить ожидание",e)} disabled={busy} onPress={()=>void run(async()=>{const current=authority.capture();const fresh=await withdrawWaitlistPreference(request,e.request.id,current,identity);if(active.current&&current())setEntries(fresh);})}><Text>{e.hold?"Убрать из листа ожидания (запись сохраняется)":"Прекратить ожидание"}</Text></Pressable>
    </View>)}
    {notice?<Text accessibilityLiveRegion="polite">{notice}</Text>:null}
    {error?<Text accessibilityRole="alert" accessibilityLiveRegion="assertive">{error}</Text>:null}
  </View>;
}
