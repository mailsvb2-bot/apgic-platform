import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {readVerifiedFeedback,submitVerifiedFeedback,verifiedFeedbackStates,type FeedbackRequest} from "../../../packages/contracts/src/verified-specialist-feedback.ts";
import type {VerifiedFeedbackView} from "../../../packages/contracts/src/generated/apgic-v1.ts";
import {readPersonalSessionJSON} from "./client-personal-session.ts";

export default function NativeVerifiedSpecialistFeedback({baseURL,sessionCookie,bookingID}:{baseURL:string;sessionCookie?:string;bookingID:string}){
 const [view,setView]=useState<VerifiedFeedbackView|null>(null),[rating,setRating]=useState(0),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const epoch=useRef(0),locked=useRef(false),timer=useRef<ReturnType<typeof setTimeout>|null>(null);
 const clear=useCallback(()=>{epoch.current++;locked.current=false;setView(null);setRating(0);setBusy(false);if(timer.current!==null){clearTimeout(timer.current);timer.current=null;}},[]);
 const requestFor=useCallback((current:()=>boolean):FeedbackRequest=>async(path,method,identity,body)=>readPersonalSessionJSON({baseURL,sessionCookie},path,{method,headers:{...(identity?{"X-Feedback-Identity":identity}:{}),...(body?{"Content-Type":"application/json"}:{})},...(body?{body}:{})},current),[baseURL,sessionCookie]);
 const fail=useCallback((cause:unknown)=>{
  const code=cause instanceof Error?cause.message:"";
  if(code==="FEEDBACK_NOT_AVAILABLE"){setError("");return;}
  setError(code==="FEEDBACK_SESSION_LOST"?"Учётная запись изменилась. Войдите снова.":"Не удалось подтвердить сохранённую оценку. Проверьте её перед новой отправкой.");
 },[]);
 const load=useCallback(async()=>{
  clear();setError("");if(AppState.currentState!=="active")return;
  setBusy(true);locked.current=true;const generation=epoch.current,current=()=>generation===epoch.current&&AppState.currentState==="active";
  try{const fresh=await readVerifiedFeedback(requestFor(current),bookingID,current);
   if(current()){setView(fresh);if(fresh.feedback)timer.current=setTimeout(()=>void load(),5000);}
  }catch(cause){if(current())fail(cause);}
  finally{if(current()){locked.current=false;setBusy(false);}}
 },[bookingID,requestFor,clear,fail]);
 useLayoutEffect(()=>{void load();const sub=AppState.addEventListener("change",state=>{clear();setError("");if(state==="active")void load();});return()=>{sub.remove();epoch.current++;locked.current=false;if(timer.current!==null)clearTimeout(timer.current);};},[clear,load]);
 async function submit(){
  if(!view||!view.eligible||view.feedback||!rating||locked.current||AppState.currentState!=="active")return;
  locked.current=true;setBusy(true);setError("");if(timer.current!==null)clearTimeout(timer.current);
  const generation=epoch.current,current=()=>generation===epoch.current&&AppState.currentState==="active";
  try{const fresh=await submitVerifiedFeedback(requestFor(current),view,rating,current);if(current()){setView(fresh);setRating(0);if(fresh.feedback)timer.current=setTimeout(()=>void load(),5000);}}
  catch(cause){if(current()){setView(null);setRating(0);fail(cause);}}
  finally{if(current()){locked.current=false;setBusy(false);}}
 }
 if(!view&&!busy&&!error)return null;
 return <View style={{gap:8}} accessibilityLabel="Оценка завершённой консультации">
  <Text accessibilityRole="header">Оценка специалиста для рейтинга</Text>
  <Text>Это оценка консультации для рейтинга. Личный отклик о состоянии сохраняется отдельно.</Text>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load()}><Text>{busy?"Проверяем оценку…":"Проверить мою оценку"}</Text></Pressable>
  {error?<Text accessibilityRole="alert">{error}</Text>:null}
  {view?.feedback?<View><Text>Ваша сохранённая оценка: {view.feedback.rating} из 5.</Text><Text>{verifiedFeedbackStates[view.feedback.state]}</Text></View>:null}
  {view&&!view.feedback&&view.eligible?<View><Text>Оцените проведённую консультацию</Text>
   {[1,2,3,4,5].map(v=><Pressable key={v} accessibilityRole="radio" accessibilityLabel={"Оценка специалиста: "+v+" из 5"} accessibilityState={{checked:rating===v,disabled:busy}} disabled={busy} onPress={()=>setRating(v)}><Text>{rating===v?"✓ ":""}{v} из 5</Text></Pressable>)}
   <Pressable accessibilityRole="button" disabled={busy||!rating} onPress={()=>void submit()}><Text>Отправить подтверждённую оценку</Text></Pressable>
  </View>:null}
  {view&&!view.feedback&&!view.eligible?<Text>Оценить можно только собственную завершённую консультацию после её окончания.</Text>:null}
 </View>;
}
