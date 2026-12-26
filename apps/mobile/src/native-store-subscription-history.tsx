import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Linking,Pressable,Text,View} from "react-native";
import type {StoreSubscriptionHistory} from "../../../packages/contracts/src/generated/apgic-v1.ts";
import {subscriptionHistoryPath,subscriptionHistoryPage,subscriptionHistoryError,subscriptionHistoryRefreshMS,subscriptionStateLabels,subscriptionPurchaseLabel} from "../../../packages/contracts/src/store-subscription-history.ts";
import {readPersonalSessionJSON,type PersonalSession} from "./client-personal-session.ts";

// Same signed owner and presentation contract as Web. Nothing persisted or sent
// to the store; management merely opens the validated external destination.
export default function NativeStoreSubscriptionHistory({baseURL,sessionCookie,expectedIdentity,onSessionLost}:PersonalSession&{expectedIdentity:string;onSessionLost:()=>void}){
 const [page,setPage]=useState<StoreSubscriptionHistory|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const path=useRef<string[]>([""]),opened=useRef(false),active=useRef<AbortController|null>(null),foreground=useRef(AppState.currentState==="active");
 const clear=useCallback(()=>{active.current?.abort();active.current=null;setPage(null);setBusy(false);},[]);
 const load=useCallback(async()=>{
  clear();setError("");setBusy(true);
  const controller=new AbortController();active.current=controller;
  const current=()=>active.current===controller&&!controller.signal.aborted;
  let timer:ReturnType<typeof setTimeout>|undefined;
  try{
   const response=await Promise.race([
    readPersonalSessionJSON({baseURL,sessionCookie},subscriptionHistoryPath(path.current.at(-1)),{signal:controller.signal},current),
    new Promise<never>((_,reject)=>{timer=setTimeout(()=>reject(new Error("SUBSCRIPTION_TIMEOUT")),5000);}),
   ]);
   if(!current())return;
   const result=subscriptionHistoryPage(response,expectedIdentity);
   if(current())setPage(result);
  }catch(cause){
   if(!current())return;
   if(cause instanceof Error&&cause.message==="SUBSCRIPTION_SESSION_CHANGED"){opened.current=false;clear();onSessionLost();return;}
   if(cause instanceof Error&&cause.message==="SUBSCRIPTION_CURSOR_NOT_FOUND")path.current=[""];
   setError(subscriptionHistoryError(cause));
  }finally{if(timer!==undefined)clearTimeout(timer);if(active.current===controller){controller.abort();active.current=null;setBusy(false);}}
 },[baseURL,sessionCookie,expectedIdentity,onSessionLost,clear]);
 useLayoutEffect(()=>{
  opened.current=false;path.current=[""];foreground.current=AppState.currentState==="active";clear();setError("");
  const subscription=AppState.addEventListener("change",state=>{
   foreground.current=state==="active";clear();if(foreground.current&&opened.current)void load();
  });
  const timer=setInterval(()=>{if(foreground.current&&opened.current&&!active.current)void load();},subscriptionHistoryRefreshMS);
  return ()=>{subscription.remove();clearInterval(timer);active.current?.abort();active.current=null;};
 },[clear,load]);
 const button=(label:string,action:()=>void,disabled=false)=><Pressable accessibilityRole="button" accessibilityState={{disabled}} disabled={disabled} onPress={action} style={{padding:12,borderWidth:1,borderRadius:8,minHeight:48}}><Text>{label}</Text></Pressable>;
 return <View style={{gap:8}} accessibilityLabel="Подписки в магазинах приложений">
  <Text style={{fontWeight:"700"}}>Подписки в магазинах приложений</Text>
  <Text>Продление и отмена выполняются в исходном магазине, а не в APGIC. Срок и дата следующего списания пока не подтверждены.</Text>
  {button(busy?"Проверяем…":"Проверить подписки",()=>{opened.current=true;path.current=[""];void load();},busy)}
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
  {page?<>
   <Text>Проверено в APGIC: {new Date(page.observed_at).toLocaleString("ru-RU")}</Text>
   {!page.items.length?<Text>Нет подтверждённых записей о подписках на этой странице.</Text>:page.items.map(item=><View key={item.entitlement_id} style={{gap:4}}>
    <Text>{item.product_ref}</Text><Text>{subscriptionStateLabels[item.access_state]}. Право по подписке: {item.access_allowed?"действует":"не действует"}.</Text>
    <Text>{subscriptionPurchaseLabel(item.access_state)} {new Date(item.purchase_recorded_at).toLocaleString("ru-RU")}{item.provider_observed_at?"; последнее событие "+new Date(item.provider_observed_at).toLocaleString("ru-RU"):"; дальнейшее состояние магазина пока не подтверждено"}.</Text>
    <Text>Срок окончания: неизвестен.</Text>
    {item.management.action==="MANAGE_EXTERNALLY"?button("Управлять подпиской в магазине",()=>{void Linking.openURL(item.management.management_target).catch(()=>setError("Не удалось открыть внешний магазин."));}):<Text>Путь управления не подтверждён. Обратитесь в поддержку.</Text>}
   </View>)}
   {button("Предыдущая",()=>{path.current.pop();void load();},path.current.length<2||busy)}
   {button("Следующая",()=>{if(page.next_cursor){path.current.push(page.next_cursor);void load();}},!page.next_cursor||busy)}
  </>:null}
 </View>;
}
