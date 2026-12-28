import {participantAttendanceLine} from "../../../packages/contracts/src/live-event-participant-attendance.ts";
import React, {useCallback, useEffect, useState, useRef} from "react";
import {ActivityIndicator, AppState, Linking, Pressable, StyleSheet, Text, View} from "react-native";
import type {LiveEvent,LiveRegistration} from "../../../packages/contracts/src/r9-live-events.ts";

import {openNativeLiveCalendar} from "./native-live-calendar.ts";
import {liveCalendarAvailable} from "../../../packages/contracts/src/booking-calendar-export.ts";
import {openNativeFreeEvent,readNativeRegistrationScope,changeNativeFreeRegistration} from "./native-live-registration-client.ts";
import {liveEventNoticeLine} from "../../../packages/contracts/src/live-event-notices.ts";
import NativeLiveSeatPanel from "./native-live-seat-panel.tsx";
type Props={baseURL:string;sessionCookie?:string;enabled:boolean};
import {liveEventCatalogPath,readLiveEventCatalogPage} from "../../../packages/contracts/src/live-event-catalog.ts";
function r9URL(base:string,path:string){return base.replace(/\/$/,"")+path}
async function jsonRequest<T>(url:string,method:"GET"|"POST"="GET"):Promise<T>{
 const response=await fetch(url,{method,headers:{"Accept":"application/json",...(method==="POST"?{"Content-Type":"application/json"}:{})},credentials:"include"});
 const result:unknown=await response.json().catch(()=>null);
 if(!response.ok)throw new Error(`Сервис мероприятий недоступен: ${response.status}`);
 return result as T;
}
/** R9 is an opt-in native surface of the same APGIC server truth. */
export function LiveEventsPanel({baseURL,sessionCookie,enabled}:Props){
 const [events,setEvents]=useState<LiveEvent[]>([]);
 const [selected,setSelected]=useState<string|null>(null);
 const [registered,setRegistered]=useState<LiveRegistration|null>(null);
 const [registeredScope,setRegisteredScope]=useState("");
 const [registeredIdentity,setRegisteredIdentity]=useState("");
 const [registrationConditional,setRegistrationConditional]=useState(false);
 const [registrationState,setRegistrationState]=useState<"CHECKING"|"KNOWN"|"UNAVAILABLE">("CHECKING");
 const [readRevision,setReadRevision]=useState(0);
 const [loading,setLoading]=useState(false);
 const [busy,setBusy]=useState(false);
 const [error,setError]=useState("");
 const [message,setMessage]=useState("");
 const liveScope=useRef("");const entryGeneration=useRef(0);const entryLock=useRef(false);const requestScope=baseURL+"|"+(sessionCookie??"")+"|"+(selected??"")+"|"+String(enabled);liveScope.current=requestScope;
 const [next,setNext]=useState<string|undefined>();
 const [catalogDataKey,setCatalogDataKey]=useState("");
 const catalogGeneration=useRef(0);const catalogLock=useRef(false);const catalogScope=useRef("");
 const catalogKey=baseURL+"|"+String(enabled);catalogScope.current=catalogKey;
 const visibleEvents=catalogDataKey===catalogKey?events:[];
 const refresh=useCallback(async(after?:string,previous:LiveEvent[] = [])=>{
  if(!enabled||(after&&catalogLock.current))return;
  catalogLock.current=true;const epoch=++catalogGeneration.current;
  const current=()=>catalogGeneration.current===epoch&&catalogScope.current===catalogKey;
  setLoading(true);setError("");
  if(!after){setEvents([]);setNext(undefined);setCatalogDataKey(catalogKey)}
  try{
   const result=readLiveEventCatalogPage(await jsonRequest<unknown>(r9URL(baseURL,liveEventCatalogPath(after))),previous);
   if(current()){setEvents(after?[...previous,...result.events]:result.events);setNext(result.next_cursor);setCatalogDataKey(catalogKey)}
  }catch{if(current()){setError(after?"Список изменился или недоступен. Обновите мероприятия.":"Мероприятия пока недоступны.");if(after){setNext(undefined);setEvents([]);setSelected(null)}}}
  finally{if(current()){catalogLock.current=false;setLoading(false)}}
 },[baseURL,enabled,catalogKey]);
 useEffect(()=>{setSelected(null);void refresh();return()=>{catalogGeneration.current++;catalogLock.current=false}},[refresh]);
 useEffect(()=>{
  const invalidate=()=>{entryGeneration.current++;entryLock.current=false;setBusy(false);setMessage("");};
  invalidate();
  const sub=AppState.addEventListener("change",()=>{invalidate();setReadRevision(n=>n+1);});
  return()=>{entryGeneration.current++;entryLock.current=false;sub.remove();};
 },[requestScope,readRevision]);
 useEffect(()=>{
  setRegistered(null);setRegisteredScope("");setRegisteredIdentity("");setRegistrationConditional(false);setRegistrationState("CHECKING");
  if(!selected||!enabled||AppState.currentState!=="active")return;
  let alive=true;
  const read=async()=>{
   try{
    const result=await readNativeRegistrationScope({baseURL,sessionCookie},selected,()=>alive&&liveScope.current===requestScope);
    if(!alive||liveScope.current!==requestScope)return;
    setRegistered(result.registration);setRegisteredIdentity(result.identity);setRegistrationConditional(result.conditional);setRegisteredScope(requestScope);setRegistrationState("KNOWN");
   }catch{if(alive){setRegistered(null);setRegistrationState("UNAVAILABLE")}}
  };
  void read();
  return ()=>{alive=false}
 },[baseURL,sessionCookie,selected,enabled,readRevision,requestScope]);
 async function change(method:"registrations"|"unregister"){
  if(entryLock.current||AppState.currentState!=="active"||!selected||!registeredIdentity||!registrationConditional||registeredScope!==requestScope||registrationState!=="KNOWN"||visibleEvents.find(event=>event.id===selected)?.price_minor!==0)return;
  entryLock.current=true;const epoch=++entryGeneration.current,current=()=>entryGeneration.current===epoch&&liveScope.current===requestScope&&AppState.currentState==="active";
  setBusy(true);setMessage("");setError("");
  try{
   const record=await changeNativeFreeRegistration({baseURL,sessionCookie},selected,{identity:registeredIdentity,registration:registered,conditional:registrationConditional},method,current);
   if(!current())return;
   setRegistered(record);setRegisteredScope(requestScope);setRegistrationState("KNOWN");
   setMessage(record.state==="REGISTERED"?"Текущая регистрация подтверждена.":"Текущая регистрация отменена.");
   const result=await jsonRequest<LiveEvent>(r9URL(baseURL,"/v1/live-events/"+encodeURIComponent(selected))).catch(()=>null);
   if(current()&&result?.id===selected)setEvents(old=>old.map(event=>event.id===selected?result:event));
  }catch{if(current()){setRegistered(null);setRegisteredScope("");setRegisteredIdentity("");setRegistrationConditional(false);setRegistrationState("UNAVAILABLE");setError("Действие не подтверждено. Повторите проверку регистрации.");}}
  finally{if(current()){entryLock.current=false;setBusy(false);}}
 }
 async function verifyAccess(){
  if(entryLock.current||AppState.currentState!=="active"||!selected||registeredScope!==requestScope||registrationState!=="KNOWN"||registered?.event_id!==selected||registered.state!=="REGISTERED"||!["PUBLISHED","LIVE"].includes(registered.event_state??"")||visibleEvents.find(event=>event.id===selected)?.price_minor!==0)return;
  const epoch=++entryGeneration.current;entryLock.current=true;setBusy(true);setError("");setMessage("");
  const current=()=>entryGeneration.current===epoch&&liveScope.current===requestScope&&AppState.currentState==="active";
  try{
   const opened=await openNativeFreeEvent({baseURL,sessionCookie},selected,registered.id,registered.identity_id,current,uri=>Linking.openURL(uri));
   if(opened&&current())setMessage("Защищённый вход открыт. Факт участия подтверждает медиасервис.");
  }catch{if(current()){setError("Не удалось подтвердить защищённый вход. Обновите регистрацию и повторите проверку.");setRegistered(null);setRegisteredScope("");setRegistrationState("UNAVAILABLE");}}
  finally{if(current()){entryLock.current=false;setBusy(false);}}
 }

 async function exportCalendar(){
  const event=visibleEvents.find(value=>value.id===selected);
  if(entryLock.current||AppState.currentState!=="active"||!event||!registered||registeredScope!==requestScope||registrationState!=="KNOWN"||!liveCalendarAvailable(registered.event_state??"",registered.state,event.price_minor===0||registered.payment_verified===true,event.ends_at))return;
  const epoch=++entryGeneration.current;entryLock.current=true;setBusy(true);setError("");
  const current=()=>entryGeneration.current===epoch&&liveScope.current===requestScope&&AppState.currentState==="active";
  try{await openNativeLiveCalendar({baseURL,sessionCookie},event.id,registered.identity_id,event.price_minor>0,registered.id,current,uri=>Linking.openURL(uri));}
  catch{if(current())setError("Экспорт не подтверждён сервером. Обновите регистрацию.");}
  finally{if(current()){entryLock.current=false;setBusy(false);}}
 }

 if(!enabled)return null;
 const event=visibleEvents.find(x=>x.id===selected);
 const visibleRegistration=registeredScope===requestScope?registered:null;const visibleState=registeredScope===requestScope?registrationState:registrationState==="UNAVAILABLE"?"UNAVAILABLE":"CHECKING";
 return <View style={styles.root} accessibilityLabel="native-r9-live-events">
  <Text style={styles.title} accessibilityRole="header">Группы и прямые эфиры</Text>
  <Text>Встречи бывают бесплатными и платными. Закрытая коммерческая операция не выдаёт доступ в эфир. Видеосервис подключается только после подтверждения готовности.</Text>
  {loading&&<ActivityIndicator accessibilityLabel="Загрузка мероприятий"/>}
  {error!==""&&<Text accessibilityRole="alert">{error}</Text>}
  {!loading&&!error&&visibleEvents.length===0&&<Text>Пока нет опубликованных мероприятий.</Text>}
  {visibleEvents.map(item=><Pressable key={item.id} accessibilityRole="button" style={styles.action}
   accessibilityLabel={`Выбрать мероприятие ${item.title}`} disabled={busy} onPress={()=>{setSelected(item.id);setMessage("");setRegistered(null);setRegisteredScope("");setRegistrationState("CHECKING");setReadRevision(n=>n+1)}}>
   <Text style={styles.strong}>{item.title}</Text>
   <Text>{new Date(item.starts_at).toLocaleString("ru-RU")} · {item.registered}/{item.capacity}</Text>
  </Pressable>)}
  {catalogDataKey===catalogKey&&next&&<Pressable accessibilityRole="button" disabled={loading||busy} onPress={()=>void refresh(next,visibleEvents)}><Text>Показать ещё</Text></Pressable>}
  <Pressable accessibilityRole="button" disabled={loading||busy} onPress={()=>void refresh()}><Text>Обновить мероприятия</Text></Pressable>
  {!event&&visibleRegistration?.event_state==="CANCELLED"&&visibleState==="KNOWN"&&<View style={styles.detail}><Text>Мероприятие отменено. Доступ закрыт.</Text><Text>{participantAttendanceLine(visibleRegistration.attendance)}</Text>{visibleRegistration.notices?.map((notice,i)=><Text key={notice.purpose+notice.created_at+i}>{liveEventNoticeLine(notice)}</Text>)}</View>}
  {event&&<View style={styles.detail}><Text style={styles.strong}>{event.title}</Text><Text>{event.description}</Text>
    <Text>Участие: {event.price_minor===0?"Бесплатно":(event.price_minor/100).toLocaleString("ru-RU")+" "+event.currency}</Text>
    <Pressable accessibilityRole="button" disabled={busy} onPress={()=>setReadRevision(n=>n+1)}><Text>Обновить регистрацию и уведомления</Text></Pressable>
    <Text>Запись: {event.recording_available?"По согласованию":"не ведётся"}</Text>
    {event.price_minor===0&&visibleState==="KNOWN"&&!registrationConditional&&<Text>Изменение регистрации временно недоступно. Обновите данные позднее.</Text>}
    {visibleState==="CHECKING"?<ActivityIndicator accessibilityLabel="Проверяем регистрацию"/>:visibleState==="UNAVAILABLE"?<View><Text accessibilityRole="alert">Статус участия не подтверждён.</Text><Pressable accessibilityRole="button" onPress={()=>setReadRevision(n=>n+1)}><Text>Повторить проверку регистрации</Text></Pressable></View>:visibleRegistration?.event_state==="CANCELLED"?<Text accessibilityRole="summary">Мероприятие отменено. Доступ закрыт.</Text>:visibleRegistration?.state==="REGISTERED"?<>
     <Text accessibilityRole="summary">{event.price_minor===0?"Вы зарегистрированы.":visibleRegistration.payment_verified?"Подтверждена оплата и регистрация.":"Регистрация сохранена, но право доступа не подтверждено."}</Text>
     {liveCalendarAvailable(visibleRegistration.event_state??"",visibleRegistration.state,event.price_minor===0||visibleRegistration.payment_verified===true,event.ends_at)&&<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void exportCalendar()}><Text>Экспорт .ics в браузере (может потребоваться вход)</Text></Pressable>}
     {event.price_minor===0&&["PUBLISHED","LIVE"].includes(visibleRegistration.event_state??"")?<Pressable accessibilityRole="button" disabled={busy} style={styles.action} onPress={()=>void verifyAccess()}><Text>Получить защищённый вход в эфир</Text></Pressable>:event.price_minor>0?<Text>Платный вход в эфир пока не настроен. Оплата и регистрация не являются медиадоступом.</Text>:null}
     {event.price_minor===0?<Pressable accessibilityRole="button" disabled={busy||!registrationConditional} style={styles.action} onPress={()=>void change("unregister")}><Text>Отменить регистрацию</Text></Pressable>:<Text>Платная регистрация не отменяется без подтверждённого возврата.</Text>}
    </>:event.price_minor>0?<NativeLiveSeatPanel key={event.id} baseURL={baseURL} sessionCookie={sessionCookie} eventID={event.id} canReserve={event.state==="PUBLISHED"&&event.commercial_status==="RESERVATION_ONLY"}/>:<Pressable accessibilityRole="button" disabled={busy||!registrationConditional||event.state!=="PUBLISHED"||event.registered>=event.capacity} style={styles.action} onPress={()=>void change("registrations")}><Text>Зарегистрироваться</Text></Pressable>}
   {visibleState==="KNOWN"&&visibleRegistration&&<Text>{participantAttendanceLine(visibleRegistration.attendance)}</Text>}
   {visibleState==="KNOWN"&&visibleRegistration?.notices?.map((notice,i)=><Text key={notice.purpose+notice.created_at+i}>{liveEventNoticeLine(notice)}</Text>)}
   {message!==""&&<Text accessibilityRole="summary">{message}</Text>}
  </View>}
 </View>;
}
const styles=StyleSheet.create({
 root:{marginTop:24,gap:12,padding:12,borderWidth:1,borderColor:"#aebfb2",borderRadius:12},
 title:{fontWeight:"800",fontSize:22},
 strong:{fontWeight:"700",fontSize:17},
 detail:{gap:12,padding:12},
 action:{padding:14,borderRadius:8,borderWidth:1,borderColor:"#748f80",minHeight:48,justifyContent:"center"}
});
