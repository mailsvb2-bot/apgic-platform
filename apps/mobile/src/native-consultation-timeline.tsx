import React,{useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {readConsultationTimeline,type ConsultationClientConfig} from "./consultation-journey-client.ts";
import {validConsultationBookingID,createConsultationViewAuthority} from "../../../packages/contracts/src/consultation-access.ts";
import {consultationTimelineFactLabel,consultationTimelineRecoveryLabel,consultationTimelineMessage,consultationTimelineStateLabel} from "../../../packages/contracts/src/consultation-timeline.ts";
import type {ConsultationTimeline} from "../../../packages/contracts/src/generated/apgic-v1";

type Props=ConsultationClientConfig&{bookingID:string;enabled:boolean;expectedRole:"CLIENT"|"SPECIALIST"};
export default function NativeConsultationTimeline({baseURL,sessionCookie,expectedIdentity,bookingID,enabled,expectedRole}:Props){
 const [timeline,setTimeline]=useState<ConsultationTimeline|null>(null);
 const [status,setStatus]=useState<"IDLE"|"CHECKING"|"DENIED"|"ABSENT"|"ERROR">("IDLE");
 const authority=useRef(createConsultationViewAuthority()).current;
 useLayoutEffect(()=>{
  const clear=()=>{authority.invalidate();setTimeline(null);setStatus("IDLE");};
  clear();
  const subscription=AppState.addEventListener("change",state=>{if(state!=="active")clear();});
  return()=>{authority.invalidate();subscription.remove();};
 },[authority,baseURL,sessionCookie,expectedIdentity,bookingID,enabled,expectedRole]);
 async function refresh(){
  if(!enabled||!validConsultationBookingID(bookingID))return;
  authority.invalidate();const current=authority.capture();
  setTimeline(null);setStatus("CHECKING");
  try{
   const value=await readConsultationTimeline({baseURL,sessionCookie,expectedIdentity},bookingID);
   if(current()){setTimeline(value);setStatus("IDLE");}
  }catch(error){
   if(!current())return;
   const code=error instanceof Error?error.message:"";
   setStatus(code==="CONSULT_SESSION_REQUIRED"?"DENIED":code==="CONSULT_NOT_FOUND"?"ABSENT":"ERROR");
  }
 }
 if(!enabled||!validConsultationBookingID(bookingID))return null;
 return <View style={{gap:8}} accessibilityLabel="Хронология сеанса">
  <Text style={{fontWeight:"700"}}>История проведения консультации</Text>
  <Text>Подтверждённые сервером факты проведения и восстановления связи.</Text>
  <Pressable accessibilityRole="button" disabled={status==="CHECKING"} onPress={()=>void refresh()} style={{padding:12,borderWidth:1,borderRadius:8}}>
   <Text>{status==="CHECKING"?"Читаем историю…":"Проверить историю сеанса"}</Text>
  </Pressable>
  {status==="DENIED"?<Text accessibilityRole="alert">Для просмотра истории требуется повторный вход.</Text>:null}
  {status==="ABSENT"?<Text>Подтверждённой истории медиасеанса пока нет.</Text>:null}
  {status==="ERROR"?<Text accessibilityRole="alert">Не удалось проверить историю на сервере. Повторите запрос.</Text>:null}
  {timeline?<View style={{gap:6}}>
   <Text>Статус сеанса: {consultationTimelineStateLabel(timeline).consultation}. Статус записи: {consultationTimelineStateLabel(timeline).booking}.</Text>
   {consultationTimelineMessage(timeline)?<Text accessibilityRole="alert">{consultationTimelineMessage(timeline)}</Text>:null}
   {timeline.facts.length===0?<Text>Подтверждённых фактов пока нет.</Text>:null}
   {timeline.facts.map((f,i)=><Text key={i+"-"+f.fact_type+"-"+f.occurred_at}>{new Date(f.occurred_at).toLocaleString("ru-RU")}: {consultationTimelineFactLabel(f)}</Text>)}
   {timeline.recovery.length>0?<Text style={{fontWeight:"700"}}>Решения после сбоев</Text>:null}
   {timeline.recovery.map((r,i)=><Text key={i+"-"+r.decided_at}>{new Date(r.decided_at).toLocaleString("ru-RU")}: {consultationTimelineRecoveryLabel(r)}</Text>)}
  </View>:null}
 </View>;
}
