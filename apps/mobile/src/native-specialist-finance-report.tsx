import React,{useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Share,Text,TextInput,View} from "react-native";
import {defaultSpecialistFinanceReportPeriod,specialistFinanceReportCSV,specialistFinanceReportFilename} from "../../../packages/contracts/src/specialist-finance-report.ts";
import {readNativeSpecialistFinanceReport} from "./native-specialist-finance-history.ts";

export default function NativeSpecialistFinanceReport({baseURL,sessionCookie,identity,onSessionLost}:{baseURL:string;sessionCookie?:string;identity:string;onSessionLost:()=>void}){
 const [period,setPeriod]=useState(defaultSpecialistFinanceReportPeriod),[busy,setBusy]=useState(false),[message,setMessage]=useState(""),[error,setError]=useState("");
 const revision=useRef(0),lock=useRef(false);
 useLayoutEffect(()=>{
  const clear=()=>{revision.current++;lock.current=false;setBusy(false);setMessage("");setError("");};
  clear();const sub=AppState.addEventListener("change",state=>{if(state!=="active")clear();});
  return()=>{revision.current++;sub.remove();};
 },[baseURL,sessionCookie,identity]);
 const exportReport=async()=>{
  if(lock.current||AppState.currentState!=="active")return;
  lock.current=true;setBusy(true);setMessage("");setError("");
  const epoch=++revision.current,current=()=>epoch===revision.current&&AppState.currentState==="active";
  try{
   const result=await readNativeSpecialistFinanceReport({baseURL,sessionCookie},identity,period.from,period.until,current);
   if(!current())return;
   const content=specialistFinanceReportCSV(result);
   if(!current())return;
   setMessage("Отчёт подготовлен: "+result.items.length+" заказов.");
   // Only the user's OS share sheet is opened; APGIC never sends this report
   // anywhere and does not persist the sensitive report on the device.
   await Share.share({title:specialistFinanceReportFilename(period.from,period.until),message:content});
  }catch(cause){
   if(current()){
    const code=cause instanceof Error?cause.message:"";
    if(code==="PERSONAL_SCOPE_SESSION_LOST"||code==="PERSONAL_SESSION_CHANGED"){onSessionLost();return;}
    setError(code==="FINANCE_REPORT_TOO_LARGE"?"В периоде более 100 заказов. Уменьшите период.":code==="FINANCE_REPORT_INVALID"?"Укажите даты ГГГГ-ММ-ДД UTC; период не более 366 дней.":"Не удалось получить подтверждённый отчёт.");
   }
  }finally{if(current()){lock.current=false;setBusy(false);}}
 };
 return <View style={{gap:8}} accessibilityLabel="Выгрузка отчёта по консультациям">
  <Text accessibilityRole="header">Выгрузка отчёта по консультациям</Text>
  <Text>UTC, дата окончания не включается. До 100 заказов в одном полном отчёте. Это не банковская выписка и не фискальный чек. CSV-текст будет передан только выбранному вами приложению.</Text>
  <TextInput accessibilityLabel="С даты UTC" editable={!busy} value={period.from} placeholder="ГГГГ-ММ-ДД" maxLength={10} onChangeText={value=>{setPeriod(p=>({...p,from:value}));setMessage("");setError("");}}/>
  <TextInput accessibilityLabel="До даты UTC (не включая)" editable={!busy} value={period.until} placeholder="ГГГГ-ММ-ДД" maxLength={10} onChangeText={value=>{setPeriod(p=>({...p,until:value}));setMessage("");setError("");}}/>
  <Pressable accessibilityRole="button" disabled={busy} accessibilityState={{busy,disabled:busy}} onPress={()=>void exportReport()} style={{minHeight:48,padding:12,borderWidth:1,borderRadius:8}}><Text>{busy?"Получаем отчёт…":"Поделиться CSV-текстом"}</Text></Pressable>
  {message?<Text accessibilityRole="summary">{message}</Text>:null}
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
 </View>;
}
