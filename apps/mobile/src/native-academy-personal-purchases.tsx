import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Linking,Pressable,Text,View} from "react-native";
import {bankOrderDetailLink,bankOrderDetails,bankOrderLabel,bankOrderCatalogLink,type BankHistory,type BankStatus} from "../../../packages/contracts/src/academy-bank-purchase.ts";
import {canonicalAPGICOrigin} from "./mobile-deep-link-client.ts";
import {academySessionRejected} from "./mobile-academy-session.ts";
import {readNativePersonalCourseOrder,readNativePersonalCoursePurchases} from "./mobile-academy-purchase.ts";

export default function NativeAcademyPersonalPurchases({baseURL,sessionCookie,identity,onSessionLost}:{baseURL:string;sessionCookie?:string;identity:string;onSessionLost:()=>void}){
 const [history,setHistory]=useState<BankHistory|null>(null),[detail,setDetail]=useState<BankStatus|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const generation=useRef(0),opened=useRef(false),cursor=useRef<string[]>([""]),selected=useRef<string|null>(null),inFlight=useRef(false);
 const clear=useCallback(()=>{generation.current++;inFlight.current=false;setBusy(false);setHistory(null);setDetail(null);},[]);
 const load=useCallback(async(openBrowser=false)=>{
  if(AppState.currentState!=="active")return;
  clear();inFlight.current=true;setBusy(true);setError("");
  const epoch=generation.current,current=()=>epoch===generation.current&&AppState.currentState==="active";
  try{
   const fresh=await readNativePersonalCoursePurchases({baseURL,sessionCookie},identity,cursor.current.at(-1)??"",current);
   if(!current()||!fresh)return;
   const exact=selected.current?await readNativePersonalCourseOrder({baseURL,sessionCookie},identity,selected.current,current):null;
   if(!current())return;
   if(openBrowser){
    if(!exact||!bankOrderCatalogLink(exact))throw new Error("Путь к покупке больше не подтверждён.");
    // Open only APGIC's own exact detail. The user must authenticate in the
    // browser if it has no signed session; checkout still needs a separate press.
    await Linking.openURL(new URL(bankOrderDetailLink(exact.order_id),canonicalAPGICOrigin).toString());return;
   }
   setHistory(fresh);setDetail(exact);
  }catch(cause){
   if(!current())return;
   if(academySessionRejected(cause)||cause instanceof Error&&cause.message==="PERSONAL_SESSION_CHANGED"){opened.current=false;clear();onSessionLost();return;}
   setError("Не удалось подтвердить покупку на сервере.");
  }finally{if(current()){inFlight.current=false;setBusy(false);}}
 },[baseURL,sessionCookie,identity,onSessionLost,clear]);
 useLayoutEffect(()=>{
  opened.current=false;cursor.current=[""];selected.current=null;clear();
  const subscription=AppState.addEventListener("change",state=>{clear();setError("");if(state==="active"&&opened.current)void load();});
  const timer=setInterval(()=>{if(opened.current&&!inFlight.current&&AppState.currentState==="active")void load();},5000);
  return()=>{subscription.remove();clearInterval(timer);generation.current++;};
 },[load,clear]);
 return <View style={{gap:8}} accessibilityLabel="Мои покупки курсов">
  <Text style={{fontWeight:"700"}}>Мои покупки курсов</Text>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{opened.current=true;cursor.current=[""];selected.current=null;void load();}}><Text>{busy?"Проверяем…":"Проверить покупки курсов"}</Text></Pressable>
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
  {history&&<View style={{gap:8}}>
   {history.orders.length===0?<Text>Покупок курсов пока нет.</Text>:history.orders.map(row=><View key={row.order_id}>
    <Text>{row.course_title} · {(row.amount_minor/100).toLocaleString("ru-RU")} ₽</Text><Text>{bankOrderLabel(row)}</Text>
    <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{selected.current=row.order_id;void load();}}><Text>Детали исходной покупки</Text></Pressable>
   </View>)}
   {cursor.current.length>1?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>{cursor.current.pop();selected.current=null;void load();}}><Text>Предыдущая страница покупок</Text></Pressable>:null}
   {history.next_cursor?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>{cursor.current.push(history.next_cursor!);selected.current=null;void load();}}><Text>Следующая страница покупок</Text></Pressable>:null}
  </View>}
  {detail?<View accessibilityLabel="Детали покупки курса" style={{gap:5}}>
   <Text>{detail.course_title}</Text>{bankOrderDetails(detail).map(line=><Text key={line}>{line}</Text>)}
   {bankOrderCatalogLink(detail)?<Pressable accessibilityRole="link" disabled={busy} onPress={()=>void load(true)}><Text>Открыть покупку в APGIC (в браузере может потребоваться вход)</Text></Pressable>:null}
   <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{selected.current=null;void load();}}><Text>Закрыть детали покупки</Text></Pressable>
  </View>:null}
 </View>;
}
