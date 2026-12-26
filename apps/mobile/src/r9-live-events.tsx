import React, {useCallback, useEffect, useState, useRef} from "react";
import {ActivityIndicator, Pressable, StyleSheet, Text, View} from "react-native";
import type {LiveEvent,LiveRegistration,LiveAccessEligibility} from "../../../packages/contracts/src/r9-live-events.ts";

import {readNativeLiveRegistration} from "./native-live-registration-client.ts";
import {liveEventNoticeLine} from "../../../packages/contracts/src/live-event-notices.ts";
import NativeLiveSeatPanel from "./native-live-seat-panel.tsx";
type Props={baseURL:string;sessionCookie?:string;enabled:boolean};
type ListResponse={events:LiveEvent[]};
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
 const [registrationState,setRegistrationState]=useState<"CHECKING"|"KNOWN"|"UNAVAILABLE">("CHECKING");
 const [readRevision,setReadRevision]=useState(0);
 const [access,setAccess]=useState<LiveAccessEligibility|null>(null);
 const [loading,setLoading]=useState(false);
 const [busy,setBusy]=useState(false);
 const [error,setError]=useState("");
 const [message,setMessage]=useState("");
 const liveScope=useRef("");const requestScope=baseURL+"|"+(sessionCookie??"")+"|"+(selected??"")+"|"+String(enabled);liveScope.current=requestScope;
 const refresh=useCallback(async()=>{
  if(!enabled)return;
  setLoading(true);setError("");
  try{
   const result=await jsonRequest<ListResponse>(r9URL(baseURL,"/v1/live-events"));
   setEvents(result.events??[]);
  }catch{setError("Мероприятия пока недоступны.")}
  finally{setLoading(false)}
 },[baseURL,enabled]);
 useEffect(()=>{void refresh()},[refresh]);
 useEffect(()=>{
  setRegistered(null);setRegisteredScope("");setRegistrationState("CHECKING");setAccess(null);
  if(!selected||!enabled)return;
  let alive=true;
  const read=async()=>{
   try{
    const result=await readNativeLiveRegistration({baseURL,sessionCookie},selected,()=>alive&&liveScope.current===requestScope);
    if(!alive||liveScope.current!==requestScope)return;
    setRegistered(result);setRegisteredScope(requestScope);setRegistrationState("KNOWN");
   }catch{if(alive){setRegistered(null);setRegistrationState("UNAVAILABLE")}}
  };
  void read();
  return ()=>{alive=false}
 },[baseURL,sessionCookie,selected,enabled,readRevision,requestScope]);
 async function change(method:"registrations"|"unregister"){
  if(!selected||registeredScope!==requestScope||registrationState!=="KNOWN"||events.find(event=>event.id===selected)?.price_minor!==0)return;
  setBusy(true);setMessage("");setError("");
  try{
   const record=await readNativeLiveRegistration({baseURL,sessionCookie},selected,()=>liveScope.current===requestScope,method);
   if(liveScope.current!==requestScope)return;
   setRegistered(record);setRegisteredScope(requestScope);setAccess(null);
   setMessage(method==="registrations"?"Регистрация подтверждена.":"Вы отменили регистрацию.");
   await refresh();
  }catch{setError("Действие недоступно. Проверьте запись и попробуйте ещё раз.")}
  finally{setBusy(false)}
 }
 async function verifyAccess(){
  if(!selected||registeredScope!==requestScope||registrationState!=="KNOWN"||registered?.event_state==="CANCELLED"||registered?.event_id!==selected||registered.state!=="REGISTERED"||events.find(event=>event.id===selected)?.price_minor!==0)return;
  setBusy(true);setError("");
  try{
   const reply=await fetch(r9URL(baseURL,`/v1/live-events/${encodeURIComponent(selected)}/access`),{credentials:"include",cache:"no-store",headers:sessionCookie?{Cookie:sessionCookie}:{}});
   if(!reply.ok)throw new Error("LIVE_ACCESS_UNAVAILABLE");const response=await reply.json() as LiveAccessEligibility;
   if(liveScope.current===requestScope)setAccess(response);
  }catch{setError("Проверка подключения сейчас недоступна.")}
  finally{setBusy(false)}
 }
 if(!enabled)return null;
 const event=events.find(x=>x.id===selected);
 const visibleRegistration=registeredScope===requestScope?registered:null;const visibleState=registeredScope===requestScope?registrationState:registrationState==="UNAVAILABLE"?"UNAVAILABLE":"CHECKING";
 return <View style={styles.root} accessibilityLabel="native-r9-live-events">
  <Text style={styles.title} accessibilityRole="header">Группы и прямые эфиры</Text>
  <Text>Встречи бывают бесплатными и платными. Закрытая коммерческая операция не выдаёт доступ в эфир. Видеосервис подключается только после подтверждения готовности.</Text>
  {loading&&<ActivityIndicator accessibilityLabel="Загрузка мероприятий"/>}
  {error!==""&&<Text accessibilityRole="alert">{error}</Text>}
  {!loading&&!error&&events.length===0&&<Text>Пока нет опубликованных мероприятий.</Text>}
  {events.map(item=><Pressable key={item.id} accessibilityRole="button" style={styles.action}
   accessibilityLabel={`Выбрать мероприятие ${item.title}`} disabled={busy} onPress={()=>{setSelected(item.id);setMessage("");setRegistered(null);setRegisteredScope("");setRegistrationState("CHECKING");setAccess(null);setReadRevision(n=>n+1)}}>
   <Text style={styles.strong}>{item.title}</Text>
   <Text>{new Date(item.starts_at).toLocaleString("ru-RU")} · {item.registered}/{item.capacity}</Text>
  </Pressable>)}
  {!event&&visibleRegistration?.event_state==="CANCELLED"&&visibleState==="KNOWN"&&<View style={styles.detail}><Text>Мероприятие отменено. Доступ закрыт.</Text>{visibleRegistration.notices?.map((notice,i)=><Text key={notice.purpose+notice.created_at+i}>{liveEventNoticeLine(notice)}</Text>)}</View>}
  {event&&<View style={styles.detail}><Text style={styles.strong}>{event.title}</Text><Text>{event.description}</Text>
    <Text>Участие: {event.price_minor===0?"Бесплатно":(event.price_minor/100).toLocaleString("ru-RU")+" "+event.currency}</Text>
    <Pressable accessibilityRole="button" disabled={busy} onPress={()=>setReadRevision(n=>n+1)}><Text>Обновить регистрацию и уведомления</Text></Pressable>
    <Text>Запись: {event.recording_available?"По согласованию":"не ведётся"}</Text>
    {visibleState==="CHECKING"?<ActivityIndicator accessibilityLabel="Проверяем регистрацию"/>:visibleState==="UNAVAILABLE"?<View><Text accessibilityRole="alert">Статус участия не подтверждён.</Text><Pressable accessibilityRole="button" onPress={()=>setReadRevision(n=>n+1)}><Text>Повторить проверку регистрации</Text></Pressable></View>:visibleRegistration?.event_state==="CANCELLED"?<Text accessibilityRole="summary">Мероприятие отменено. Доступ закрыт.</Text>:visibleRegistration?.state==="REGISTERED"?<>
     <Text accessibilityRole="summary">{event.price_minor===0?"Вы зарегистрированы.":visibleRegistration.payment_verified?"Подтверждена оплата и регистрация.":"Регистрация сохранена, но право доступа не подтверждено."}</Text>
     {event.price_minor===0?<Pressable accessibilityRole="button" disabled={busy} style={styles.action} onPress={()=>void verifyAccess()}><Text>Проверить подключение</Text></Pressable>:<Text>Платный вход в эфир пока не настроен. Оплата и регистрация не являются медиадоступом.</Text>}
     {event.price_minor===0?<Pressable accessibilityRole="button" disabled={busy} style={styles.action} onPress={()=>void change("unregister")}><Text>Отменить регистрацию</Text></Pressable>:<Text>Платная регистрация не отменяется без подтверждённого возврата.</Text>}
     {access&&<Text accessibilityRole="summary">{access.reason_code==="LIVE_PROVIDER_TICKET_NOT_CONFIGURED"?"Сервис видеосвязи пока не выдал доступ.":access.reason_code}</Text>}
    </>:event.price_minor>0?<NativeLiveSeatPanel key={event.id} baseURL={baseURL} sessionCookie={sessionCookie} eventID={event.id} canReserve={event.state==="PUBLISHED"&&event.commercial_status==="RESERVATION_ONLY"}/>:<Pressable accessibilityRole="button" disabled={busy||event.state!=="PUBLISHED"||event.registered>=event.capacity} style={styles.action} onPress={()=>void change("registrations")}><Text>Зарегистрироваться</Text></Pressable>}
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
