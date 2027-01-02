import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Linking,Pressable,Text,View} from "react-native";
import {bankOrderDetailLink,bankOrderDetails,bankOrderLabel,bankOrderCatalogLink,type BankHistory,type BankStatus} from "../../../packages/contracts/src/academy-bank-purchase.ts";
import {canonicalAPGICOrigin} from "./mobile-deep-link-client.ts";
import {academySessionRejected} from "./mobile-academy-session.ts";
import {readNativePersonalCourseOrder,readNativePersonalCoursePurchases} from "./mobile-academy-purchase.ts";

const sessionRejected=(cause:unknown)=>academySessionRejected(cause)||(cause as {status?:number}|null)?.status===403||cause instanceof Error&&cause.message==="PERSONAL_SESSION_CHANGED";

export default function NativeAcademyPersonalPurchases({baseURL,sessionCookie,identity,onSessionLost}:{baseURL:string;sessionCookie?:string;identity:string;onSessionLost:()=>void}){
 const [history,setHistory]=useState<BankHistory|null>(null),[detail,setDetail]=useState<BankStatus|null>(null),[busy,setBusy]=useState(false),[detailBusy,setDetailBusy]=useState(false),[error,setError]=useState(""),[detailError,setDetailError]=useState("");
 const generation=useRef(0),detailGeneration=useRef(0),opened=useRef(false),cursor=useRef<string[]>([""]),selected=useRef<string|null>(null),inFlight=useRef(false),detailInFlight=useRef(false);
 const clearDetail=useCallback(()=>{detailGeneration.current++;detailInFlight.current=false;setDetailBusy(false);setDetail(null);setDetailError("");},[]);
 const clear=useCallback(()=>{generation.current++;inFlight.current=false;setBusy(false);setHistory(null);clearDetail();},[clearDetail]);
 const revoke=useCallback(()=>{opened.current=false;selected.current=null;clear();onSessionLost();},[clear,onSessionLost]);
 const loadDetail=useCallback(async(order:string,openBrowser=false)=>{
  if(AppState.currentState!=="active"||selected.current!==order)return;
  clearDetail();detailInFlight.current=true;setDetailBusy(true);
  const scope=generation.current,epoch=detailGeneration.current,current=()=>scope===generation.current&&epoch===detailGeneration.current&&selected.current===order&&AppState.currentState==="active";
  try{
   const exact=await readNativePersonalCourseOrder({baseURL,sessionCookie},identity,order,current);
   if(!current()||!exact)return;
   setDetail(exact);
   if(openBrowser){
    if(!bankOrderCatalogLink(exact))throw new Error("Путь к покупке больше не подтверждён.");
    await Linking.openURL(new URL(bankOrderDetailLink(exact.order_id),canonicalAPGICOrigin).toString());
   }
  }catch(cause){
   if(!current())return;
   if(sessionRejected(cause)){revoke();return;}
   setDetailError("Не удалось подтвердить исходную покупку на сервере.");
  }finally{if(current()){detailInFlight.current=false;setDetailBusy(false);}}
 },[baseURL,sessionCookie,identity,clearDetail,revoke]);
 const load=useCallback(async()=>{
  if(AppState.currentState!=="active")return;
  clear();inFlight.current=true;setBusy(true);setError("");
  const epoch=generation.current,current=()=>epoch===generation.current&&AppState.currentState==="active";
  // A selected historical order has its own signed read lane. List pagination
  // and transport errors must neither hide it nor authorize it.
  if(selected.current)void loadDetail(selected.current);
  try{
   const fresh=await readNativePersonalCoursePurchases({baseURL,sessionCookie},identity,cursor.current.at(-1)??"",current);
   if(current()&&fresh)setHistory(fresh);
  }catch(cause){
   if(!current())return;
   if(sessionRejected(cause)){revoke();return;}
   setError("Не удалось загрузить список покупок.");
  }finally{if(current()){inFlight.current=false;setBusy(false);}}
 },[baseURL,sessionCookie,identity,clear,loadDetail,revoke]);
 useLayoutEffect(()=>{
  opened.current=false;cursor.current=[""];selected.current=null;clear();
  const subscription=AppState.addEventListener("change",state=>{clear();setError("");if(state==="active"&&opened.current)void load();});
  const timer=setInterval(()=>{if(opened.current&&!inFlight.current&&!detailInFlight.current&&AppState.currentState==="active")void load();},5000);
  return()=>{subscription.remove();clearInterval(timer);generation.current++;};
 },[load,clear]);
 return <View style={{gap:8}} accessibilityLabel="Мои покупки курсов">
  <Text style={{fontWeight:"700"}}>Мои покупки курсов</Text>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{opened.current=true;cursor.current=[""];selected.current=null;void load();}}><Text>{busy?"Проверяем…":"Проверить покупки курсов"}</Text></Pressable>
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
  {history&&<View style={{gap:8}}>
   {history.orders.length===0?<Text>Покупок курсов пока нет.</Text>:history.orders.map(row=><View key={row.order_id}>
    <Text>{row.course_title} · {(row.amount_minor/100).toLocaleString("ru-RU")} ₽</Text><Text>{bankOrderLabel(row)}</Text>
    <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{selected.current=row.order_id;void loadDetail(row.order_id);}}><Text>Детали исходной покупки</Text></Pressable>
   </View>)}
   {cursor.current.length>1?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>{cursor.current.pop();selected.current=null;void load();}}><Text>Предыдущая страница покупок</Text></Pressable>:null}
   {history.next_cursor?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>{cursor.current.push(history.next_cursor!);selected.current=null;void load();}}><Text>Следующая страница покупок</Text></Pressable>:null}
  </View>}
  {detailError?<View><Text accessibilityRole="alert">{detailError}</Text>{selected.current?<Pressable accessibilityRole="button" disabled={detailBusy} onPress={()=>void loadDetail(selected.current!)}><Text>Проверить исходный заказ</Text></Pressable>:null}</View>:null}
  {detailBusy?<Text>Проверяем исходный заказ…</Text>:null}
  {detail?<View accessibilityLabel="Детали покупки курса" style={{gap:5}}>
   <Text>{detail.course_title}</Text>{bankOrderDetails(detail).map(line=><Text key={line}>{line}</Text>)}
   {bankOrderCatalogLink(detail)?<Pressable accessibilityRole="link" disabled={detailBusy} onPress={()=>void loadDetail(detail.order_id,true)}><Text>Открыть покупку в APGIC (в браузере может потребоваться вход)</Text></Pressable>:null}
   <Pressable accessibilityRole="button" onPress={()=>{selected.current=null;clearDetail();}}><Text>Закрыть детали покупки</Text></Pressable>
  </View>:null}
 </View>;
}
