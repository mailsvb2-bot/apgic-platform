import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {bookingNoticeHistoryRequest,bookingNoticeHistoryDeliveryLines,bookingNoticeHistoryTitle,bookingNoticeHistorySubject,parseBookingNoticeHistory,type BookingNoticeHistoryPage,type BookingNoticeRole} from "../../../packages/contracts/src/booking-notices.ts";
import {readPersonalBookingScope,readPersonalSessionJSON} from "./client-personal-session.ts";

export default function NativeBookingNotices({baseURL,sessionCookie,identity,onSessionLost}:{baseURL:string;sessionCookie?:string;identity:string;onSessionLost:()=>void}){
 const [page,setPage]=useState<BookingNoticeHistoryPage|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const epoch=useRef(0),expiry=useRef<ReturnType<typeof setTimeout>|null>(null),opened=useRef(false),trail=useRef<string[]>([""]),role=useRef<BookingNoticeRole>("CLIENT");
 const clear=useCallback(()=>{epoch.current++;if(expiry.current!==null)clearTimeout(expiry.current);expiry.current=null;setPage(null);setBusy(false);},[]);
 const load=useCallback(async()=>{
  clear();if(AppState.currentState!=="active")return;
  setBusy(true);setError("");const generation=epoch.current,current=()=>generation===epoch.current&&AppState.currentState==="active";
  const session={baseURL,sessionCookie},controller=new AbortController();
  let timer:ReturnType<typeof setTimeout>|undefined;
  try{
   if((await readPersonalBookingScope(session,current,undefined,undefined,identity)).identity_id!==identity)throw new Error("SESSION");
   const after=trail.current.at(-1)??"",selectedRole=role.current,request=bookingNoticeHistoryRequest(selectedRole,identity,after);
   const res=await Promise.race([readPersonalSessionJSON(session,request.path,{...request.init,signal:controller.signal},current),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(new Error("TIMEOUT"));},5000);})]);
   if(res.status===401||res.status===403)throw new Error("SESSION");
   if(!res.ok)throw new Error("UNAVAILABLE");
   const result=parseBookingNoticeHistory(res.value,identity,selectedRole,after);
   if((await readPersonalBookingScope(session,current,undefined,undefined,identity)).identity_id!==identity)throw new Error("SESSION");
   if(!current())return;setPage(result);
   expiry.current=setTimeout(()=>{clear();if(opened.current)void load();},5000);
  }catch(cause){if(!current())return;if(cause instanceof Error&&["SESSION","PERSONAL_SCOPE_SESSION_LOST","PERSONAL_SESSION_CHANGED"].includes(cause.message)){clear();opened.current=false;onSessionLost();return;}setError("Не удалось подтвердить историю уведомлений.");}
  finally{if(timer!==undefined)clearTimeout(timer);if(current())setBusy(false);}
 },[baseURL,sessionCookie,identity,onSessionLost,clear]);
 useLayoutEffect(()=>{opened.current=false;trail.current=[""];role.current="CLIENT";clear();setError("");const sub=AppState.addEventListener("change",state=>{clear();if(state==="active"&&opened.current)void load();});return()=>{sub.remove();epoch.current++;if(expiry.current!==null)clearTimeout(expiry.current);};},[clear,load]);
 return <View style={{gap:8}} accessibilityLabel="История уведомлений о записях">
 <Text accessibilityRole="header">История уведомлений о записях</Text>
 <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{opened.current=true;trail.current=[""];void load();}}><Text>{busy?"Проверяем…":"Проверить уведомления"}</Text></Pressable>
 {opened.current&&<View style={{flexDirection:"row",gap:8}}>{(["CLIENT","SPECIALIST"] as const).map(r=><Pressable key={r} accessibilityRole="button" accessibilityState={{selected:role.current===r}} disabled={busy} onPress={()=>{role.current=r;trail.current=[""];void load();}}><Text>{r==="CLIENT"?"Как клиент":"Как специалист"}</Text></Pressable>)}</View>}
 {error?<Text accessibilityRole="alert">{error}</Text>:null}
 {page&&<View style={{gap:8}}>
 {page.items.length===0&&<Text>Нет уведомлений о записях.</Text>}
 {page.items.map(item=><View key={item.notice_id}><Text>{bookingNoticeHistoryTitle(item)}</Text><Text>{new Date(item.created_at).toLocaleString("ru-RU")}</Text><Text>{bookingNoticeHistorySubject(item)}</Text>{bookingNoticeHistoryDeliveryLines(item).map(line=><Text key={line}>{line}</Text>)}</View>)}
 <Text>Страница {trail.current.length}</Text>
 <Pressable accessibilityRole="button" disabled={busy||trail.current.length===1} onPress={()=>{trail.current.pop();void load();}}><Text>Более новые уведомления</Text></Pressable>
 <Pressable accessibilityRole="button" disabled={busy||!page.next_cursor} onPress={()=>{if(page.next_cursor){trail.current.push(page.next_cursor);void load();}}}><Text>Более ранние уведомления</Text></Pressable>
 </View>}
 </View>;
}
