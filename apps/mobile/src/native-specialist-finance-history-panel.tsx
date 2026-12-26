import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {specialistFinanceHistoryLines} from "../../../packages/contracts/src/specialist-finance-history.ts";
import type {SpecialistFinanceHistory} from "../../../packages/contracts/src/generated/apgic-v1.ts";
import NativeSpecialistFinanceReport from "./native-specialist-finance-report.tsx";
import {readNativeSpecialistFinanceHistory} from "./native-specialist-finance-history.ts";

export default function NativeSpecialistFinanceHistoryPanel({baseURL,sessionCookie,identity,onSessionLost}:{baseURL:string;sessionCookie?:string;identity:string;onSessionLost:()=>void}){
 const [page,setPage]=useState<SpecialistFinanceHistory|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const generation=useRef(0),path=useRef<string[]>([""]),opened=useRef(false),expiry=useRef<ReturnType<typeof setTimeout>|null>(null);
 const clear=useCallback(()=>{generation.current++;if(expiry.current!==null){clearTimeout(expiry.current);expiry.current=null;}setPage(null);setBusy(false);},[]);
 const load=useCallback(async()=>{
  if(AppState.currentState!=="active")return;
  clear();setError("");setBusy(true);
  const epoch=generation.current,current=()=>epoch===generation.current&&AppState.currentState==="active";
  try{
   const fresh=await readNativeSpecialistFinanceHistory({baseURL,sessionCookie},identity,path.current.at(-1)??"",current);
   if(!current())return;
   setPage(fresh);
   expiry.current=setTimeout(()=>{clear();if(opened.current)void load();},5000);
  }catch(cause){
   if(!current())return;
   const code=cause instanceof Error?cause.message:"";
   if(code==="PERSONAL_SCOPE_SESSION_LOST"||code==="PERSONAL_SESSION_CHANGED"){opened.current=false;clear();onSessionLost();return;}
   if(code==="FINANCE_HISTORY_CURSOR_CHANGED")path.current=[""];
   setError("Не удалось подтвердить историю. Обновите список.");
  }finally{if(current())setBusy(false);}
 },[baseURL,sessionCookie,identity,onSessionLost,clear]);
 useLayoutEffect(()=>{
  opened.current=false;path.current=[""];clear();setError("");
  const sub=AppState.addEventListener("change",state=>{clear();if(state==="active"&&opened.current){path.current=[""];void load();}});
  return()=>{sub.remove();generation.current++;if(expiry.current!==null)clearTimeout(expiry.current);};
 },[load,clear]);
 return <View style={{gap:8}} accessibilityLabel="История расчётов специалиста">
  <Text accessibilityRole="header">История расчётов специалиста</Text>
  <Text>Только ваши консультационные заказы. Деньги проводит платёжный провайдер; это не кошелёк APGIC.</Text>
  <NativeSpecialistFinanceReport baseURL={baseURL} sessionCookie={sessionCookie} identity={identity} onSessionLost={onSessionLost}/>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{opened.current=true;path.current=[""];void load();}}><Text>{busy?"Проверяем…":"Проверить расчёты и выплаты"}</Text></Pressable>
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
  {page&&<View style={{gap:8}}>
   <Text>Проверено: {new Date(page.observed_at).toLocaleString("ru-RU")}</Text>
   {page.items.length===0?<Text>Нет консультационных заказов специалиста на этой странице.</Text>:null}
   {page.items.map(item=><View key={item.status.order_id} style={{gap:4}}><Text>Заказ {item.status.order_id}</Text>{specialistFinanceHistoryLines(item,value=>new Date(value).toLocaleString("ru-RU")).map(([label,value])=><Text key={label}>{label}: {value}</Text>)}</View>)}
   <Pressable accessibilityRole="button" disabled={busy||path.current.length<2} onPress={()=>{path.current.pop();void load();}}><Text>Предыдущая страница</Text></Pressable>
   <Pressable accessibilityRole="button" disabled={busy||!page.next_cursor} onPress={()=>{if(page.next_cursor){path.current.push(page.next_cursor);void load();}}}><Text>Следующая страница</Text></Pressable>
  </View>}
 </View>;
}
