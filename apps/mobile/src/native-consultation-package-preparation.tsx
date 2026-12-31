import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {personalDateTime} from "../../../packages/contracts/src/client-personal.ts";
import type {ConsultationPackageView,ConsultationPackageTerms,ConsultationPackagePreparation} from "../../../packages/contracts/src/generated/apgic-v1.ts";
import {consultationPackagePath,consultationPackageReadback,consultationPackageMessage,consultationPackagePlanningLabel,consultationPackagePresentation,consultationPackagePreparationLabel,consultationPackageIdempotencyKey,requireConsultationPackagePreparation,consultationPackagePagePath,consultationPackageVisiblePreparations,consultationPackageOfferPrepared,type ConsultationPackagePage} from "../../../packages/contracts/src/consultation-package.ts";
import {readPersonalSessionJSON,type PersonalSession} from "./client-personal-session.ts";

export default function NativeConsultationPackagePreparation({baseURL,sessionCookie,identity,zone,onSessionLost}:PersonalSession&{identity:string;zone:string;onSessionLost:()=>void}){
 const [view,setView]=useState<ConsultationPackageView|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const active=useRef<AbortController|null>(null),opened=useRef(false),keys=useRef(new Map<string,string>()),page=useRef<ConsultationPackagePage>({});
 const clear=useCallback(()=>{active.current?.abort();active.current=null;setView(null);setBusy(false);},[]);
 const load=useCallback(async(command?:{terms:ConsultationPackageTerms}|{cancel:ConsultationPackagePreparation},nextPage?:ConsultationPackagePage)=>{
  if(active.current||AppState.currentState!=="active")return;if(nextPage)page.current=nextPage;setBusy(true);setError("");setView(null);
  const controller=new AbortController();active.current=controller;const current=()=>active.current===controller&&!controller.signal.aborted&&AppState.currentState==="active";
  const request=(path:string,init:RequestInit={})=>readPersonalSessionJSON({baseURL,sessionCookie},path,{...init,signal:controller.signal},current);
  let timeout:ReturnType<typeof setTimeout>|undefined;
  const verify=async()=>{
   if(command){
    const terms="terms" in command?command.terms:null,cancel="cancel" in command?command.cancel:null;
    const id=terms?terms.id:cancel!.id;
    const key=terms?(keys.current.get(id)??consultationPackageIdempotencyKey(id)):"";
    if(terms)keys.current.set(id,key);
    try{
     const resp=await request(consultationPackagePath+(terms?`/${terms.product_id}/preparation`:`/preparations/${cancel!.id}`),{method:terms?"POST":"DELETE",headers:{"X-APGIC-Request":"consultation-package-v1","X-Checkout-Identity":identity,"Content-Type":"application/json",...(terms?{"Idempotency-Key":key}:{})},...(terms?{body:JSON.stringify({terms_id:id})}:{})});
     if(resp.status===401||resp.status===403)throw new Error("CONSULTATION_PACKAGE_SESSION_CHANGED");
     if(!resp.ok)throw new Error("CONSULTATION_PACKAGE_UNAVAILABLE");
     const confirmed=requireConsultationPackagePreparation(resp.value,identity);
     if(terms&&confirmed.terms.id!==terms.id||cancel&&confirmed.id!==cancel.id)throw new Error("CONSULTATION_PACKAGE_RESPONSE_INVALID");
     if(!current())throw new Error("CONSULTATION_PACKAGE_SESSION_CHANGED");
     if(terms)keys.current.delete(id);
    }catch(cause){if(!current())throw cause;if(cause instanceof Error&&cause.message==="CONSULTATION_PACKAGE_SESSION_CHANGED")throw cause;setError("Действие не подтверждено. Проверяем текущее состояние без повторного заказа.");}
   }
   const response=await request(consultationPackagePagePath(page.current),{headers:{"X-Checkout-Identity":identity}});
   return consultationPackageReadback(response.status,response.value,identity);
  };
  try{
   const fresh=await Promise.race([verify(),new Promise<never>((_,reject)=>{timeout=setTimeout(()=>reject(new Error("CONSULTATION_PACKAGE_TIMEOUT")),8000);})]);
   if(current()){setView(fresh);for(const prep of consultationPackageVisiblePreparations(fresh))if(prep.state==="CANCELLED"||prep.state==="EXPIRED")keys.current.delete(prep.terms.id);}
  }catch(cause){if(!current())return;if(cause instanceof Error&&cause.message==="CONSULTATION_PACKAGE_SESSION_CHANGED"){opened.current=false;clear();onSessionLost();return;}setError("Не удалось подтвердить предложения пакетов. Повторите проверку.");}
  finally{if(timeout!==undefined)clearTimeout(timeout);if(active.current===controller){controller.abort();active.current=null;setBusy(false);}}
 },[baseURL,sessionCookie,identity,onSessionLost,clear]);
 useLayoutEffect(()=>{
  opened.current=false;keys.current.clear();page.current={};clear();setError("");
  const listener=AppState.addEventListener("change",state=>{clear();if(state==="active"&&opened.current)void load();});
  const timer=setInterval(()=>{if(opened.current&&AppState.currentState==="active")void load();},5000);
  return()=>{listener.remove();clearInterval(timer);active.current?.abort();active.current=null;};
 },[clear,load]);
 const button=(label:string,action:()=>void,disabled=false)=><Pressable accessibilityRole="button" disabled={disabled} accessibilityState={{disabled}} onPress={action} style={{padding:12,borderWidth:1,borderRadius:8,minHeight:48}}><Text>{label}</Text></Pressable>;
 return <View style={{gap:8}} accessibilityLabel="Пакеты консультаций"><Text style={{fontWeight:"700"}}>Пакеты консультаций</Text><Text>{consultationPackageMessage}</Text>
  {button("Проверить пакеты консультаций",()=>{opened.current=true;void load(undefined,{});},busy)}
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
  {view?<><Text>Подтверждённые условия предложения</Text>{!view.offers.length?<Text>Нет настроенных предложений.</Text>:view.offers.map(t=><View key={t.id} style={{gap:4}}><Text>{t.product_name}</Text><Text>{t.service_name}: {consultationPackagePresentation(t)} · {consultationPackagePlanningLabel(t)}</Text>{button("Подготовить без оплаты: "+t.product_name,()=>void load({terms:t}),busy||consultationPackageOfferPrepared(view,t.product_id))}</View>)}
   {view.next_offer_cursor?button("Следующие предложения",()=>{void load(undefined,{...page.current,offer:view.next_offer_cursor});},busy):null}
   {page.current.offer?button("Первые предложения",()=>{void load(undefined,{...page.current,offer:undefined});},busy):null}
   <Text>Моя подготовка</Text>{!consultationPackageVisiblePreparations(view).length?<Text>Нет сохранённых подготовок.</Text>:consultationPackageVisiblePreparations(view).map(p=><View key={p.id} style={{gap:4}}><Text>{p.terms.product_name}</Text><Text>{consultationPackagePreparationLabel[p.state]} · {consultationPackagePresentation(p.terms)} · {consultationPackagePlanningLabel(p.terms)}</Text><Text>До {personalDateTime(p.expires_at,zone)} · заказ и запись не созданы.</Text>{["PREPARED","STALE_TERMS","BLOCKED"].includes(p.state)?button("Отменить подготовку: "+p.terms.product_name,()=>void load({cancel:p}),busy):null}</View>)}
   {view.next_preparation_cursor?button("Более ранняя подготовка",()=>{void load(undefined,{...page.current,preparation:view.next_preparation_cursor});},busy):null}
   {page.current.preparation?button("Последняя подготовка",()=>{void load(undefined,{...page.current,preparation:undefined});},busy):null}</>:null}
 </View>;
}
