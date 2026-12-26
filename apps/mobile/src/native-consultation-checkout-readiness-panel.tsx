import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import type {ConsultationCheckoutReadiness} from "../../../packages/contracts/src/generated/apgic-v1";
import {consultationCheckoutReadinessLines} from "../../../packages/contracts/src/consultation-checkout-readiness.ts";
import {readNativeConsultationCheckoutReadiness} from "./native-consultation-checkout-readiness.ts";
export default function NativeConsultationCheckoutReadinessPanel({baseURL,sessionCookie,identity,onSessionLost}:{baseURL:string;sessionCookie?:string;identity:string;onSessionLost:()=>void}){
 const [page,setPage]=useState<ConsultationCheckoutReadiness|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const generation=useRef(0),cursor=useRef<string[]>([""]),opened=useRef(false),expiry=useRef<ReturnType<typeof setTimeout>|null>(null);
 const clear=useCallback(()=>{generation.current++;if(expiry.current!==null){clearTimeout(expiry.current);expiry.current=null}setPage(null);setBusy(false)},[]);
 const load=useCallback(async()=>{
  if(AppState.currentState!=="active")return;
  clear();setError("");setBusy(true);const epoch=generation.current,current=()=>epoch===generation.current&&AppState.currentState==="active";
  try{
   const fresh=await readNativeConsultationCheckoutReadiness({baseURL,sessionCookie},identity,cursor.current.at(-1)??"",current);
   if(!current())return;setPage(fresh);expiry.current=setTimeout(()=>{clear();if(opened.current)void load()},5000);
  }catch(cause){if(!current())return;const code=cause instanceof Error?cause.message:"";
   if(["PERSONAL_SCOPE_SESSION_LOST","PERSONAL_SESSION_CHANGED","CONSULTATION_READINESS_SESSION_CHANGED"].includes(code)){opened.current=false;clear();onSessionLost();return}
   setError("Не удалось подтвердить готовность оплаты. Обновите список.");
  }finally{if(current())setBusy(false)}
 },[baseURL,sessionCookie,identity,onSessionLost,clear]);
 useLayoutEffect(()=>{cursor.current=[""];opened.current=false;clear();setError("");
  const sub=AppState.addEventListener("change",state=>{clear();if(state==="active"&&opened.current){cursor.current=[""];void load()}});
  return()=>{sub.remove();generation.current++;if(expiry.current!==null)clearTimeout(expiry.current)};
 },[load,clear]);
 return <View style={{gap:8}} accessibilityLabel="Готовность оплаты консультаций">
  <Text accessibilityRole="header">Готовность оплаты консультаций</Text>
  <Text>Только ваши предложения. Проверка не подключает банк и не выполняет финансовых операций.</Text>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{opened.current=true;cursor.current=[""];void load()}}><Text>{busy?"Проверяем…":"Проверить готовность оплаты"}</Text></Pressable>
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
  {page&&<View style={{gap:8}}><Text>Проверено: {new Date(page.observed_at).toLocaleString("ru-RU")}</Text>
   {page.items.length===0?<Text>Нет консультационных предложений на этой странице.</Text>:null}
   {page.items.map(item=><View key={item.offer_id} style={{gap:4}}>{consultationCheckoutReadinessLines(item).map((line,i)=><Text key={i}>{line}</Text>)}</View>)}
   <Pressable accessibilityRole="button" disabled={busy||cursor.current.length<2} onPress={()=>{cursor.current.pop();void load()}}><Text>Предыдущая страница</Text></Pressable>
   <Pressable accessibilityRole="button" disabled={busy||!page.next_cursor} onPress={()=>{if(page.next_cursor){cursor.current.push(page.next_cursor);void load()}}}><Text>Следующая страница</Text></Pressable>
  </View>}
 </View>
}
