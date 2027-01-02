import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {personalDateTime,consultationPurchaseSummary,consultationPurchaseMayOpen,personalBookingLabel,type ConsultationPurchasePage} from "../../../packages/contracts/src/client-personal.ts";
import {readNativeConsultationPurchases,readNativeConsultationPurchaseExact} from "./native-consultation-purchases.ts";
import {createNativeConsultationReadOwner} from "./consultation-journey-client.ts";
import NativeConsultationAccess from "./native-consultation-access.tsx";
import type {MediaObservation} from "./diagnostics-center.ts";
type Access={booking:string;mode:"ACTIVE"|"REVIEW";verified:boolean};
function sessionChanged(cause:unknown){return cause instanceof Error&&["CONSULTATION_PURCHASE_SESSION_CHANGED","PERSONAL_SESSION_CHANGED"].includes(cause.message);}
export default function NativeConsultationPurchaseHistory({baseURL,sessionCookie,identity,zone,consultationEnabled,selected,onSelect,onSessionLost,onMediaObservation}:{baseURL:string;sessionCookie?:string;identity:string;zone:string;consultationEnabled:boolean;selected:string|null;onSelect:(id:string|null)=>void;onSessionLost:()=>void;onMediaObservation?:(value:MediaObservation|null)=>void}){
 const [page,setPage]=useState<ConsultationPurchasePage|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const [access,setAccess]=useState<Access|null>(null),[accessError,setAccessError]=useState("");
 const exactReader=useRef<ReturnType<typeof createNativeConsultationReadOwner>|null>(null);
 const epoch=useRef(0),opened=useRef(false),cursors=useRef([""]),running=useRef(false),selection=useRef<string|null>(null);
 selection.current=selected;
 const clearPage=useCallback(()=>{epoch.current++;running.current=false;setPage(null);setBusy(false);},[]);
 const revoke=useCallback(()=>{opened.current=false;clearPage();exactReader.current?.dispose();setAccess(null);onSelect(null);onSessionLost();},[clearPage,onSelect,onSessionLost]);
 const load=useCallback(async()=>{
  clearPage();setError("");setBusy(true);running.current=true;
  const generation=epoch.current,current=()=>generation===epoch.current&&AppState.currentState==="active";
  try{
   const result=await readNativeConsultationPurchases({baseURL,sessionCookie},identity,cursors.current.at(-1)??"",current);
   if(current())setPage(result);
  }catch(cause){
   if(!current())return;
   if(sessionChanged(cause)){revoke();return;}
   if(cause instanceof Error&&cause.message==="CONSULTATION_PURCHASE_CURSOR_NOT_FOUND")cursors.current=[""];
   setError("Не удалось подтвердить заказы консультаций. Обновите список.");
  }finally{if(current()){running.current=false;setBusy(false);}}
 },[baseURL,sessionCookie,identity,revoke,clearPage]);
 // The list is disposable; the exact selected consultation is not a list row.
 // It retains its child and pending request identities across foreground changes.
 useLayoutEffect(()=>{
  opened.current=false;cursors.current=[""];clearPage();onSelect(null);setAccess(null);setError("");setAccessError("");
  const sub=AppState.addEventListener("change",state=>{clearPage();if(state==="active"&&opened.current)void load();});
  const timer=setInterval(()=>{if(opened.current&&AppState.currentState==="active"&&!running.current&&!selection.current)void load();},5000);
  return()=>{sub.remove();clearInterval(timer);epoch.current++;};
 },[load,clearPage,onSelect]);
 useLayoutEffect(()=>{
  if(!selected){setAccess(null);setAccessError("");return;}
  const stale=()=>setAccess(previous=>previous?.booking===selected?{...previous,verified:false}:previous);
  stale();setAccessError("");
  const reader=createNativeConsultationReadOwner({foreground:AppState.currentState==="active",mutationBusy:()=>false,stale,
   read:async current=>{
    try{
     const row=await readNativeConsultationPurchaseExact({baseURL,sessionCookie},identity,selected,current);
     if(!current())return;
     const mode=row&&consultationPurchaseMayOpen(row);
     if(!mode){setAccess(null);onSelect(null);setError("Доступ по выбранному заказу больше не подтверждён.");return;}
     setAccess({booking:selected,mode,verified:true});setAccessError("");
    }catch(cause){
     if(!current())return;
     if(sessionChanged(cause)){revoke();return;}
     stale();setAccessError("Не удалось подтвердить выбранный заказ. Повторите проверку.");
    }
   }});
  exactReader.current=reader;reader.request();
  const sub=AppState.addEventListener("change",state=>reader.foreground(state==="active"));
  const timer=setInterval(()=>reader.request(),12000);
  return()=>{reader.dispose();sub.remove();clearInterval(timer);if(exactReader.current===reader)exactReader.current=null;};
 },[selected,baseURL,sessionCookie,identity,revoke,onSelect]);
 const button=(label:string,onPress:()=>void,disabled=false)=><Pressable accessibilityRole="button" onPress={onPress} disabled={disabled||busy} style={{padding:12,minHeight:48,borderWidth:1,borderRadius:8}}><Text>{label}</Text></Pressable>;
 const pinned=access?.booking===selected?access:null;
 return <View style={{gap:8}} accessibilityLabel="Мои заказы консультаций">
  <Text accessibilityRole="header" style={{fontWeight:"700"}}>Мои заказы консультаций</Text>
  <Text>Заказы расположены по дате оформления, независимо от переносов встреч.</Text>
  {button(busy?"Проверяем…":"Проверить заказы консультаций",()=>{opened.current=true;cursors.current=[""];void load();exactReader.current?.request();})}
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
  {page?<View style={{gap:8}}>
   <Text>Проверено: {personalDateTime(page.observed_at,zone)}</Text>
   {page.items.length===0?<Text>Заказов консультаций нет.</Text>:page.items.map(row=>{
    const action=consultationPurchaseMayOpen(row);
    return <View key={row.order_id} style={{gap:4}}>
     <Text>{row.specialist_name}</Text><Text>Заказ оформлен: {personalDateTime(row.order_created_at,zone)}</Text>
     <Text>Запись: {personalDateTime(row.starts_at,zone)} — {personalDateTime(row.ends_at,zone)}. {personalBookingLabel[row.state]}.</Text>
     {consultationPurchaseSummary(row.consultation_purchase).map(line=><Text key={line}>{line}</Text>)}
     {action?button(action==="REVIEW"?"Открыть отклик о завершённой консультации":"Открыть консультацию",()=>{
      if(selected===row.booking_id){exactReader.current?.request();return;}
      setAccess({booking:row.booking_id,mode:action,verified:false});onSelect(row.booking_id);
     },!consultationEnabled):null}
    </View>;
   })}
   {button("Предыдущая",()=>{cursors.current.pop();void load();},cursors.current.length<2)}
   {button("Следующая",()=>{if(page.next_cursor){cursors.current.push(page.next_cursor);void load();}},!page.next_cursor)}
  </View>:null}
  {selected&&!pinned?.verified?<>
   <Text accessibilityRole="alert">{accessError||"Проверяем актуальный доступ к выбранной консультации…"}</Text>
   {accessError?button("Повторить проверку выбранного заказа",()=>exactReader.current?.request()):null}
   {button("Вернуться к записям",()=>onSelect(null))}
  </>:null}
  {pinned?<View style={pinned.verified?undefined:{display:"none"}} accessibilityElementsHidden={!pinned.verified} importantForAccessibility={pinned.verified?"auto":"no-hide-descendants"}>
   <NativeConsultationAccess key={identity+":"+pinned.booking} expectedIdentity={identity} baseURL={baseURL} sessionCookie={sessionCookie} enabled={consultationEnabled} navigationVerified={pinned.verified} ownedBookingID={pinned.booking} reviewOnly={pinned.mode==="REVIEW"} onClose={()=>onSelect(null)} onAccessLost={revoke} onMediaObservation={onMediaObservation}/>
  </View>:null}
 </View>;
}
