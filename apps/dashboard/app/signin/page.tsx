"use client";
import { useEffect } from "react";
import { api } from "../lib";
import { SignIn } from "../welcome/access";

export default function Page() {
  // Someone already signed in goes straight to the dashboard.
  useEffect(() => { api("GET", "/v1/me").then(() => location.replace("/"), () => {}); }, []);
  return <SignIn onDone={() => location.replace("/")} />;
}
