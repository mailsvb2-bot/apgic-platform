import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {bookingNoticePath,bookingNoticeDeliveryLines,bookingNoticeLabels,parseBookingNotices} from "../../../packages/contracts/src/booking-notices.ts";
import type {BookingNoticePage} from "../../../packages/contracts/src/generated/apgic-v1.ts";
import {readPersonalBookingScope,readPersonalSessionJSON} from "./client-personal-session.ts";

export default function NativeBookingNotices({baseURL,sessionCookie,identity,onSessionLost}:{baseURL:string;sessionCookie?:string;identity:string;onSessionLost:()=>void}){
 const [page,setPage]=useState<BookingNoticePage|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const epoch=useRef(0),expiry=useRef<ReturnType<typeof setTimeout>|null>(null),opened=useRef(false);
 const clear=useCallback(()=>{epoch.current++;if(expiry.current!==null)clearTimeout(expiry.current);expiry.current=null;setPage(null);setBusy(false);},[]);
 const load=useCallback(async()=>{
  clear();if(AppState.currentState!=="active")return;
  setBusy(true);setError("");const generation=epoch.current,current=()=>generation===epoch.current&&AppState.currentState==="active";
  const session={baseURL,sessionCookie},controller=new AbortController();
  let timer:ReturnType<typeof setTimeout>|undefined;
  try{
   if((await readPersonalBookingScope(session,current)).identity_id!==identity)throw new Error("SESSION");
   const res=await Promise.race([readPersonalSessionJSON(session,bookingNoticePath,{signal:controller.signal,headers:{"X-Booking-Notice-Identity":identity}},current),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(new Error("TIMEOUT"));},5000);})]);
   if(res.status===401||res.status===403)throw new Error("SESSION");
   if(!res.ok)throw new Error("UNAVAILABLE");
   const result=parseBookingNotices(res.value,identity);
   if((await readPersonalBookingScope(session,current)).identity_id!==identity)throw new Error("SESSION");
   if(!current())return;setPage(result);
   expiry.current=setTimeout(()=>{clear();if(opened.current)void load();},5000);
  }catch(cause){if(!current())return;if(cause instanceof Error&&["SESSION","PERSONAL_SCOPE_SESSION_LOST","PERSONAL_SESSION_CHANGED"].includes(cause.message)){clear();opened.current=false;onSessionLost();return;}setError("Не удалось подтвердить историю уведомлений.");}
  finally{if(timer!==undefined)clearTimeout(timer);if(current())setBusy(false);}
 },[baseURL,sessionCookie,identity,onSessionLost,clear]);
 useLayoutEffect(()=>{opened.current=false;clear();setError("");const sub=AppState.addEventListener("change",state=>{clear();if(state==="active"&&opened.current)void load();});return()=>{sub.remove();epoch.current++;if(expiry.current!==null)clearTimeout(expiry.current);};},[clear,load]);
 return <View style={{gap:8}} accessibilityLabel="История уведомлений о записях">
 <Text accessibilityRole="header">История уведомлений о записях</Text>
 <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{opened.current=true;void load();}}><Text>{busy?"Проверяем…":"Проверить уведомления"}</Text></Pressable>
 {error?<Text accessibilityRole="alert">{error}</Text>:null}
 {page&&<View style={{gap:8}}>{page.truncated&&<Text>Показаны только последние 50 уведомлений.</Text>}
 {page.items.length===0&&<Text>Нет уведомлений о записях.</Text>}
 {page.items.map(item=><View key={item.notice_id}><Text>{item.recipient_role==="SPECIALIST"?"Специалист: ":"Клиент: "}{bookingNoticeLabels[item.purpose]}</Text><Text>{new Date(item.created_at).toLocaleString("ru-RU")}</Text><Text>Запись {item.booking_id}</Text>{bookingNoticeDeliveryLines(item).map(line=><Text key={line}>{line}</Text>)}</View>)}</View>}
 </View>;
}
