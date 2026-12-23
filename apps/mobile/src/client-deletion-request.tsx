import React,{useLayoutEffect,useRef,useState} from "react";
import {Linking,Pressable,Text,TextInput,View} from "react-native";
import {readPersonalSessionJSON} from "./client-personal-session.ts";

type SubscriptionExit={entitlement_id:string;action:string;management_target:string;billing_cancelled_by_apgic:boolean;reason_code:string};
type Receipt={subscription_exits?:SubscriptionExit[];id:string;state:string;source:string;created_at:string;updated_at:string;notice:string;idempotent:boolean};
type Factor={enrolled:boolean;ready_at?:string;secret_base32?:string};
const path="/v1/client/account-deletion-requests";

function parse(v:unknown):Receipt{
  if(!v||typeof v!=="object")throw Error("invalid receipt");
  const x=v as Partial<Receipt>;
  if(!x.id||!x.state||!["WEB","IOS","ANDROID"].includes(x.source??"")||
     !x.created_at||!x.updated_at||typeof x.notice!=="string"||typeof x.idempotent!=="boolean")
    throw Error("invalid receipt");
  return x as Receipt;
}
function parseFactor(v:unknown):Factor{
  if(!v||typeof v!=="object"||typeof (v as Factor).enrolled!=="boolean")
    throw Error("invalid factor status");
  return v as Factor;
}

export default function ClientDeletionRequest({baseURL,source,sessionCookie}:{baseURL:string;source:"IOS"|"ANDROID";sessionCookie?:string}){
  const [state,setState]=useState<Receipt|null>(null);
  const [factor,setFactor]=useState<Factor|null>(null);
  const [secret,setSecret]=useState("");
  const [code,setCode]=useState("");
  const [verified,setVerified]=useState(false);
  const [confirmed,setConfirmed]=useState(false);
  const [busy,setBusy]=useState(false);
  const [message,setMessage]=useState("");
  const [authRequired,setAuthRequired]=useState(false);
  const epoch=useRef(0);
  const alive=useRef(false);
  const busyRef=useRef(false);
  const valid=(token:number)=>alive.current&&token===epoch.current;
  const clearFactor=()=>{setFactor(null);setSecret("");setCode("");setVerified(false);};
  const request=async(token:number,suffix="",init:RequestInit={})=>{
    const response=await readPersonalSessionJSON({baseURL,sessionCookie},path+suffix,init,()=>valid(token));
    if(response.status===401){
      clearFactor();setState(null);setConfirmed(false);setAuthRequired(true);
      setMessage("Требуется действующая сессия.");
      throw Error("DELETION_SESSION_REQUIRED");
    }
    // A denied step-up must not leave the old one-time secret or an earlier
    // verification usable. Wrong-code and other 403 responses stay visible.
    if(response.status===403){setSecret("");setCode("");setVerified(false);}
    return response;
  };
  const act=async(fn:(token:number)=>Promise<void>)=>{
    if(!alive.current||busyRef.current)return;
    busyRef.current=true;setBusy(true);setMessage("");
    const token=++epoch.current;
    try{await fn(token);}
    catch(error){if(valid(token)&&!(error instanceof Error&&error.message==="DELETION_SESSION_REQUIRED"))setMessage("Действие не выполнено. Проверьте подключение и повторите попытку.");}
    finally{if(valid(token)){busyRef.current=false;setBusy(false);}}
  };
  const load=()=>act(async token=>{
    const res=await request(token);
    if(!valid(token))return;
    if(res.status===403){clearFactor();setState(null);setConfirmed(false);setAuthRequired(true);setMessage("Требуется действующая сессия.");return;}
    if(res.status===404){setAuthRequired(false);setState(null);clearFactor();return;}
    if(!res.ok)throw Error("status unavailable");
    const result=parse(res.value);
    if(valid(token)){setAuthRequired(false);setState(result);clearFactor();}
  });
  // No background factor check: deletion operations cannot invalidate an
  // otherwise valid personal workspace before the user opens this action.
  useLayoutEffect(()=>{
    epoch.current++;alive.current=true;busyRef.current=false;
    setState(null);clearFactor();setConfirmed(false);setBusy(false);setMessage("");setAuthRequired(false);
    void load();
    return()=>{alive.current=false;epoch.current++;};
  },[baseURL,sessionCookie,source]);
  const submit=()=>act(async token=>{
    if(!confirmed||state)return;
    const res=await request(token,"",{method:"POST",
      headers:{"content-type":"application/json"},body:JSON.stringify({source})});
    if(!valid(token))return;
    if(res.status===403){clearFactor();setState(null);setConfirmed(false);setAuthRequired(true);setMessage("Требуется действующая сессия.");return;}
    if(!res.ok)throw Error("submit unavailable");
    const result=parse(res.value);
    if(valid(token))setState(result);
  });
  const readFactor=()=>act(async token=>{
    const res=await request(token,"/factor");
    if(!valid(token))return;
    if(!res.ok)throw Error("factor unavailable");
    const result=parseFactor(res.value);
    if(valid(token))setFactor(result);
  });
  const enroll=()=>act(async token=>{
    const res=await request(token,"/factor/enroll",{
      method:"POST",
      headers:{"content-type":"application/json","X-APGIC-Deletion-Factor":"enroll-v1"},
      body:JSON.stringify({acknowledge:true}),
    });
    if(!valid(token))return;
    if(!res.ok)throw Error("enrollment unavailable");
    const result=parseFactor(res.value);
    if(!result.enrolled||!result.secret_base32)throw Error("missing enrollment secret");
    if(valid(token)){setFactor(result);setSecret(result.secret_base32);}
  });
  const verify=()=>act(async token=>{
    if(!/^\d{6}$/.test(code))throw Error("invalid code");
    const res=await request(token,"/factor/verify",{
      method:"POST",
      headers:{"content-type":"application/json","X-APGIC-Deletion-Factor":"verify-v1"},
      body:JSON.stringify({code}),
    });
    if(!valid(token))return;
    if(!res.ok){setMessage("Код неверен или 24-часовой срок ожидания не закончился.");return;}
    if(valid(token)){setCode("");setSecret("");setVerified(true);}
  });
  const reconfirm=()=>act(async token=>{
    if(!verified)return;
    const res=await request(token,"/reconfirm",{
      method:"POST",
      headers:{"content-type":"application/json","X-APGIC-Deletion-Confirmation":"verified-step-up-v1"},
      body:JSON.stringify({confirm:true}),
    });
    if(!valid(token))return;
    if(!res.ok){setMessage("Подтверждение отклонено. Проверьте одноразовый код.");return;}
    const result=parse(res.value);
    if(valid(token)){setState(result);setVerified(false);}
  });
  const action=(label:string,callback:()=>void,disabled=false)=>
    <Pressable accessibilityRole="button" disabled={disabled||busy} onPress={callback}
      style={{padding:12,minHeight:48,borderWidth:1,borderRadius:8}}>
      <Text>{label}</Text>
    </Pressable>;
  return <View accessibilityLabel="Удаление учётной записи" style={{gap:8,paddingVertical:14}}>
    <Text style={{fontWeight:"700"}}>Удаление учётной записи</Text>
    <Text>Запрос не равен стиранию. До завершения сохраняются обязательные финансовые и юридические доказательства.</Text>
    {authRequired?null:state?<View style={{gap:8}}>
      <Text>Запрос: {state.id}</Text><Text>Статус: {state.state}</Text><Text>{state.notice}</Text>
      {state.subscription_exits?.length?<View style={{gap:8}}>
        <Text style={{fontWeight:"700"}}>Внешние подписки</Text>
        <Text>Удаление аккаунта APGIC не отменяет списания магазина. Проверьте подписки и отключите продление в магазине отдельно.</Text>
        {state.subscription_exits.map(exit=><View key={exit.entitlement_id}>
          {exit.action==="MANAGE_EXTERNALLY"&&["https://apps.apple.com/account/subscriptions","https://play.google.com/store/account/subscriptions"].includes(exit.management_target)?
            action(exit.management_target.includes("apple.com")?"Управлять подпиской Apple":"Управлять подпиской Google Play",()=>{void Linking.openURL(exit.management_target).catch(()=>setMessage("Не удалось открыть магазин. Откройте настройки подписок магазина вручную."));}):
            <Text>Не удалось определить магазин подписки. Обратитесь в поддержку.</Text>}
        </View>)}
      </View>:null}
      {state.state==="REQUESTED"?<View style={{gap:8}}>
        <Text>Подтвердите личность через приложение одноразовых кодов.
          Новый фактор активируется через 24 часа.</Text>
        {action("Проверить готовность подтверждения",()=>void readFactor())}
        {!factor?.enrolled?action("Подключить приложение кодов",()=>void enroll()):null}
        {secret?<Text>Однократный секрет для приложения-аутентификатора: {secret}</Text>:null}
        {factor?.enrolled?<View style={{gap:8}}>
          <Text>Проверка доступна после: {factor.ready_at??"уточните статус"}</Text>
          <TextInput accessibilityLabel="Одноразовый код удаления" keyboardType="number-pad"
            maxLength={6} value={code} onChangeText={v=>setCode(v.replace(/\D/g,""))}
            style={{borderWidth:1,padding:12,borderRadius:8}}/>
          {action("Проверить код",()=>void verify(),code.length!==6)}
          {verified?action("Подтвердить личность для удаления",()=>void reconfirm()):null}
        </View>:null}
      </View>:null}
    </View>:<View style={{gap:8}}>
      <Pressable accessibilityRole="checkbox" accessibilityState={{checked:confirmed}}
        onPress={()=>setConfirmed(v=>!v)} style={{padding:12,borderWidth:1}}>
        <Text>{confirmed?"☑":"☐"} Понимаю, что подаю запрос, а не удаляю данные немедленно</Text>
      </Pressable>
      {action("Подать запрос на удаление",()=>void submit(),!confirmed)}
    </View>}
    {action("Обновить статус удаления",()=>void load())}
    {message?<Text accessibilityRole="alert">{message}</Text>:null}
  </View>;
}
