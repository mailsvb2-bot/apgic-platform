import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {personalDateTime,consultationPurchaseSummary,consultationPurchaseMayOpen,personalBookingLabel,type ConsultationPurchasePage} from "../../../packages/contracts/src/client-personal.ts";
import {readNativeConsultationPurchases} from "./native-consultation-purchases.ts";
import NativeConsultationAccess from "./native-consultation-access.tsx";
import type {MediaObservation} from "./diagnostics-center.ts";
export default function NativeConsultationPurchaseHistory({baseURL,sessionCookie,identity,zone,consultationEnabled,selected,onSelect,onSessionLost,onMediaObservation}:{baseURL:string;sessionCookie?:string;identity:string;zone:string;consultationEnabled:boolean;selected:string|null;onSelect:(id:string|null)=>void;onSessionLost:()=>void;onMediaObservation?:(value:MediaObservation|null)=>void}){
 const [page,setPage]=useState<ConsultationPurchasePage|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const epoch=useRef(0),opened=useRef(false),cursors=useRef([""]),running=useRef(false),selection=useRef<string|null>(null);
 selection.current=selected;
 const clear=useCallback(()=>{epoch.current++;running.current=false;setPage(null);onSelect(null);setBusy(false);},[onSelect]);
 const load=useCallback(async()=>{
  clear();setError("");setBusy(true);running.current=true;
  const generation=epoch.current,current=()=>generation===epoch.current;
  try{
   const result=await readNativeConsultationPurchases({baseURL,sessionCookie},identity,cursors.current.at(-1)??"",current);
   if(current())setPage(result);
  }catch(cause){
   if(!current())return;
   if(cause instanceof Error&&["CONSULTATION_PURCHASE_SESSION_CHANGED","PERSONAL_SESSION_CHANGED"].includes(cause.message)){opened.current=false;clear();onSessionLost();return;}
   if(cause instanceof Error&&cause.message==="CONSULTATION_PURCHASE_CURSOR_NOT_FOUND")cursors.current=[""];
   setError("Не удалось подтвердить заказы консультаций. Обновите список.");
  }finally{if(current()){running.current=false;setBusy(false);}}
 },[baseURL,sessionCookie,identity,onSessionLost,clear]);
 useLayoutEffect(()=>{
  opened.current=false;cursors.current=[""];clear();setError("");
  const sub=AppState.addEventListener("change",state=>{clear();if(state==="active"&&opened.current)void load();});
  const timer=setInterval(()=>{if(opened.current&&AppState.currentState==="active"&&!running.current&&!selection.current)void load();},5000);
  return()=>{sub.remove();clearInterval(timer);epoch.current++;};
 },[load,clear]);
 const button=(label:string,onPress:()=>void,disabled=false)=><Pressable accessibilityRole="button" onPress={onPress} disabled={disabled||busy} style={{padding:12,minHeight:48,borderWidth:1,borderRadius:8}}><Text>{label}</Text></Pressable>;
 return <View style={{gap:8}} accessibilityLabel="Мои заказы консультаций">
  <Text accessibilityRole="header" style={{fontWeight:"700"}}>Мои заказы консультаций</Text>
  <Text>Заказы расположены по дате оформления, независимо от переносов встреч.</Text>
  {button(busy?"Проверяем…":"Проверить заказы консультаций",()=>{opened.current=true;cursors.current=[""];void load();})}
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
  {page?<View style={{gap:8}}>
   <Text>Проверено: {personalDateTime(page.observed_at,zone)}</Text>
   {page.items.length===0?<Text>Заказов консультаций нет.</Text>:page.items.map(row=>{
    const action=consultationPurchaseMayOpen(row);
    return <View key={row.order_id} style={{gap:4}}>
     <Text>{row.specialist_name}</Text><Text>Заказ оформлен: {personalDateTime(row.order_created_at,zone)}</Text>
     <Text>Запись: {personalDateTime(row.starts_at,zone)} — {personalDateTime(row.ends_at,zone)}. {personalBookingLabel[row.state]}.</Text>
     {consultationPurchaseSummary(row.consultation_purchase).map(line=><Text key={line}>{line}</Text>)}
     {action?button(action==="REVIEW"?"Открыть отклик о завершённой консультации":"Открыть консультацию",()=>onSelect(row.booking_id),!consultationEnabled):null}
     {selected===row.booking_id&&action?<NativeConsultationAccess key={identity+":"+row.booking_id} expectedIdentity={identity} baseURL={baseURL} sessionCookie={sessionCookie} enabled={consultationEnabled} ownedBookingID={row.booking_id} reviewOnly={action==="REVIEW"} onClose={()=>onSelect(null)} onAccessLost={onSessionLost} onMediaObservation={onMediaObservation}/>:null}
    </View>;
   })}
   {button("Предыдущая",()=>{cursors.current.pop();void load();},cursors.current.length<2)}
   {button("Следующая",()=>{if(page.next_cursor){cursors.current.push(page.next_cursor);void load();}},!page.next_cursor)}
  </View>:null}
 </View>;
}
