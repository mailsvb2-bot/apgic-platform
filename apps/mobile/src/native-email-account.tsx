import React,{useEffect,useRef,useState} from "react";
import {Pressable,Text,TextInput,View} from "react-native";
import {canonicalAPGICOrigin,extractAccountEmailLink} from "./mobile-deep-link-client.ts";
import NativeAccountSessions from "./native-account-sessions.tsx";
import {clearUserScopedLocalState,secureCredentialStorage} from "./secure-local-storage.ts";

type Mode="login"|"register"|"reset"|"complete"|"mfa";
export type AccountStatus={authenticated:boolean;legacy_session:boolean;email:string;registration_available:boolean;registration_pending?:boolean;privileged:boolean};

export async function accountRequest(path:string,body?:object):Promise<Response>{
 return fetch(new URL("/v1/account/email/"+path,canonicalAPGICOrigin).toString(),{
  method:body===undefined?"GET":"POST",credentials:"include",cache:"no-store",
  headers:{Accept:"application/json","Content-Type":"application/json",Origin:canonicalAPGICOrigin},
  ...(body===undefined?{}:{body:JSON.stringify(body)}),
 });
}

export default function NativeEmailAccount({onChanged,incomingLink="",onLinkConsumed}:{onChanged:(signedIn?:boolean)=>void;incomingLink?:string;onLinkConsumed?:()=>void}){
 const [mode,setMode]=useState<Mode>("login");
 const [email,setEmail]=useState("");
 const [showPassword,setShowPassword]=useState(false);
 const [pendingVerify,setPendingVerify]=useState(false);
 const [password,setPassword]=useState("");
 const [repeat,setRepeat]=useState("");
 const [code,setCode]=useState("");
 const [loginProof,setLoginProof]=useState("");
 const [proof,setProof]=useState("");
 const [notice,setNotice]=useState("");
 const [busy,setBusy]=useState(false);
 const [account,setAccount]=useState<AccountStatus|null>(null);
 const lock=useRef(false);
 useEffect(()=>{
  let active=true;
  accountRequest("status").then(async r=>{if(r.ok&&active){const value=await r.json() as AccountStatus;if(!active)return;setAccount(value);if(value.registration_pending&&!value.authenticated&&!incomingLink&&!lock.current){setPendingVerify(true);setMode(previous=>previous==="login"?"complete":previous)}}}).catch(()=>{});
  return()=>{active=false};
 },[]);
 useEffect(()=>{
  if(!incomingLink||lock.current)return;
  const link=extractAccountEmailLink(incomingLink);
  if(!link)return;
  onLinkConsumed?.();
  setProof(link.token);setPendingVerify(link.purpose==="verify");setMode("complete");
  if(link.purpose!=="verify"){setNotice("Установите новый пароль.");return;}
  lock.current=true;setBusy(true);
  void (async()=>{
   try{
    const r=await accountRequest("complete",{token:link.token,verify:true});
    if(!r.ok)throw new Error("Подтверждение не удалось. Используйте последнюю ссылку на устройстве, где начали регистрацию.");
    const result=await r.json() as {authenticated?:boolean};
    setProof("");setPendingVerify(false);setMode("login");
    if(result.authenticated){
     try{await clearUserScopedLocalState();await secureCredentialStorage.clear();}
     finally{onChanged(true);}
    }else setNotice("Почта подтверждена. Войдите в аккаунт.");
   }catch(e){setNotice(e instanceof Error?e.message:"Не удалось подтвердить почту.");}
   finally{lock.current=false;setBusy(false);}
  })();
 },[incomingLink,busy,onChanged,onLinkConsumed]);
 function change(next:Mode){setLoginProof("");setMode(next);setPassword("");setRepeat("");setCode("");setNotice("");}
 async function submit(){
  if(lock.current)return;
  if((mode==="register"||(mode==="complete"&&!pendingVerify))&&(password.length<12||password!==repeat)){setNotice("Пароли должны совпадать, не менее 12 символов.");return;}
  const pasted=extractAccountEmailLink(proof.trim());
  const verify=pasted?pasted.purpose==="verify":pendingVerify;
  const token=proof.trim().match(/^(?:https:\/\/apgic\.ru\/account#(?:register|reset|verify)=)?([A-Za-z0-9_-]{43})$/)?.[1];
  if(mode==="complete"&&!token){setNotice("Вставьте ссылку или код из письма.");return;}
  lock.current=true;setBusy(true);setNotice("");
  try{
   const body=mode==="mfa"?{email,code,login_proof:loginProof}:mode==="login"?{email,password}:mode==="complete"?(verify?{token,verify:true}:{token,password}):mode==="register"?{email,password}:{email};
   const r=await accountRequest(mode==="mfa"?"login":mode,body);
   if(!r.ok)throw new Error(r.status===429?"Слишком много попыток.":r.status===409?"Сначала сохраните доступ к текущему аккаунту.":"Не удалось выполнить запрос.");
   if(mode==="login"||mode==="mfa"||mode==="complete"){
    const result=await r.json() as {authenticated?:boolean;mfa_required?:boolean;login_proof?:string};
    if(result.mfa_required&&result.login_proof){setLoginProof(result.login_proof);setMode("mfa");return;}
    if(mode==="complete"&&!result.authenticated){setProof("");setPendingVerify(false);change("login");setNotice("Почта подтверждена. Войдите в аккаунт.");return;}
    if(!result.authenticated)throw new Error("Не удалось войти.");
    setLoginProof("");setProof("");
    try{await clearUserScopedLocalState();await secureCredentialStorage.clear();}
    finally{onChanged(true);}
   }
   else{setPendingVerify(mode==="register");change("complete");setNotice("Откройте ссылку из письма. Если приложение не открылось, скопируйте ссылку сюда.");}
  }catch(e){setNotice(e instanceof Error?e.message:"Не удалось выполнить запрос.");}
  finally{setPassword("");setRepeat("");setCode("");setBusy(false);lock.current=false;}
 }
 async function resend(){
  if(lock.current)return;
  lock.current=true;setBusy(true);
  try{
   const r=await accountRequest("resend",{});
   if(!r.ok)throw new Error("Подождите минуту или начните регистрацию заново, если срок истёк.");
   setNotice("Новое письмо запрошено. Можно открыть любую действующую ссылку.");
  }catch(e){setNotice(e instanceof Error?e.message:"Повторная отправка недоступна.");}
  finally{lock.current=false;setBusy(false);}
 }
 async function logout(){
  if(lock.current)return;
  lock.current=true;setBusy(true);
  try{
   const r=await accountRequest("logout",{});
   if(!r.ok)throw new Error("Сначала привяжите email или повторите попытку.");
   try{await clearUserScopedLocalState();await secureCredentialStorage.clear();}
   finally{onChanged(false);}
  }catch(e){setNotice(e instanceof Error?e.message:"Выход недоступен.");}
  finally{lock.current=false;setBusy(false);}
 }
 return <View accessibilityLabel="Учётная запись APGIC" style={{padding:12,gap:8,borderWidth:1,borderColor:"#9ca3af",borderRadius:8}}>
  <Text>{account?.authenticated?"Вы вошли как "+account.email:"Вход и регистрация"}</Text>
  {account?.legacy_session?<Text>Привяжите email, чтобы сохранить текущий аккаунт.</Text>:null}
  {account?.registration_available===false?<Text>Отправка писем временно недоступна.</Text>:null}
  {(!account?.authenticated||mode==="complete"||mode==="mfa")&&<>
  {mode!=="complete"&&mode!=="mfa"?<TextInput accessibilityLabel="Email" autoCapitalize="none" keyboardType="email-address" autoCorrect={false} value={email} onChangeText={setEmail} editable={!busy} placeholder="Email"/>:null}
  {mode==="complete"&&pendingVerify?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void resend()}><Text>Отправить письмо повторно</Text></Pressable>:null}
  {mode==="complete"?<TextInput accessibilityLabel="Ссылка из письма" autoCapitalize="none" autoCorrect={false} value={proof} onChangeText={value=>{setProof(value);const parsed=extractAccountEmailLink(value.trim());if(parsed)setPendingVerify(parsed.purpose==="verify")}} editable={!busy} placeholder="Ссылка или код из письма"/>:null}
  {mode==="login"||mode==="register"||(mode==="complete"&&!pendingVerify)?<TextInput accessibilityLabel="Пароль" secureTextEntry={!showPassword} value={password} onChangeText={setPassword} editable={!busy} placeholder="Пароль"/>:null}
  {mode==="register"||(mode==="complete"&&!pendingVerify)?<TextInput accessibilityLabel="Повторите пароль" secureTextEntry={!showPassword} value={repeat} onChangeText={setRepeat} editable={!busy} placeholder="Повторите пароль"/>:null}
  {mode!=="reset"&&mode!=="mfa"&&!(mode==="complete"&&pendingVerify)?<Pressable accessibilityRole="button" onPress={()=>setShowPassword(v=>!v)}><Text>{showPassword?"Скрыть пароль":"Показать пароль"}</Text></Pressable>:null}
  {mode==="mfa"?<><Text>Введите одноразовый код из приложения-аутентификатора. Подтверждение пароля действует 3 минуты.</Text><TextInput accessibilityLabel="Одноразовый код" keyboardType="number-pad" maxLength={6} value={code} onChangeText={v=>setCode(v.replace(/[^0-9]/g,""))} editable={!busy} placeholder="Шестизначный код"/></>:null}
  <Pressable accessibilityRole="button" disabled={busy||(mode==="mfa"&&!/^\d{6}$/.test(code))||((mode==="register"||mode==="reset")&&account?.registration_available===false)} onPress={()=>void submit()}><Text>{mode==="login"?"Войти":mode==="mfa"?"Подтвердить":mode==="complete"?(pendingVerify?"Подтвердить email":"Подтвердить и установить пароль"):mode==="register"?"Зарегистрироваться":"Отправить письмо"}</Text></Pressable>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>change("register")}><Text>Регистрация</Text></Pressable>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>change("login")}><Text>Вход</Text></Pressable>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>change("reset")}><Text>Забыли пароль?</Text></Pressable>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>change("complete")}><Text>У меня есть письмо</Text></Pressable>
  </>}
  {account?.authenticated?<><NativeAccountSessions /><Pressable accessibilityRole="button" disabled={busy} onPress={()=>void logout()}><Text>Выйти</Text></Pressable></>:null}
  <Text accessibilityLiveRegion="polite">{notice}</Text>
 </View>;
}
