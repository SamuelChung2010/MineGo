"""Runs the Microsoft login of the Python reference (JakobDev 8.0) against the
same canned service answers as research/verify/whitebox/zz_verify_msa_test.go
and prints which exception each case raises.

Usage (from any directory):
    PYTHONPATH=<clone of minecraft-launcher-lib> python msa_parity.py
"""
import json

import requests_mock

import minecraft_launcher_lib as mll
from minecraft_launcher_lib import exceptions

TOKEN = "https://login.microsoftonline.com/consumers/oauth2/v2.0/token"
REFRESH = "https://login.live.com/oauth20_token.srf"
XBL = "https://user.auth.xboxlive.com/user/authenticate"
XSTS = "https://xsts.auth.xboxlive.com/xsts/authorize"
MCLOGIN = "https://api.minecraftservices.com/authentication/login_with_xbox"
PROFILE = "https://api.minecraftservices.com/minecraft/profile"

HAPPY = {
    ("POST", TOKEN): (200, {"token_type": "bearer", "scope": "XboxLive.signin offline_access", "expires_in": 3600, "access_token": "MS_AT", "refresh_token": "MS_RT"}),
    ("POST", REFRESH): (200, {"token_type": "bearer", "scope": "XboxLive.signin offline_access", "expires_in": 3600, "access_token": "MS_AT2", "refresh_token": "MS_RT2"}),
    ("POST", XBL): (200, {"Token": "XBL_TOKEN", "DisplayClaims": {"xui": [{"uhs": "UHS123"}]}}),
    ("POST", XSTS): (200, {"Token": "XSTS_TOKEN", "DisplayClaims": {"xui": [{"uhs": "UHS123"}]}}),
    ("POST", MCLOGIN): (200, {"username": "0", "roles": [], "access_token": "MC_AT", "token_type": "Bearer", "expires_in": 86400}),
    ("GET", PROFILE): (200, {"id": "0123456789abcdef0123456789abcdef", "name": "TestPlayer", "skins": [], "capes": []}),
}

CASES = [
    ("happy path", {}, False, None),
    ("azure app not permitted (403 from login_with_xbox)",
     {("POST", MCLOGIN): (403, {"path": "/authentication/login_with_xbox", "errorMessage": "Invalid app registration, see https://aka.ms/AppRegInfo for more information"})},
     False, exceptions.AzureAppNotPermitted),
    ("account does not own Minecraft (404 from profile)",
     {("GET", PROFILE): (404, {"path": "/minecraft/profile", "errorType": "NOT_FOUND", "error": "NOT_FOUND", "errorMessage": "The server has not found anything matching the request URI", "developerMessage": "The server has not found anything matching the request URI"})},
     False, exceptions.AccountNotOwnMinecraft),
    ("invalid refresh token (400 invalid_grant)",
     {("POST", REFRESH): (400, {"error": "invalid_grant", "error_description": "The provided value for the 'refresh_token' argument is not valid."})},
     True, exceptions.InvalidRefreshToken),
    ("account without Xbox profile (401 XErr 2148916233 from XSTS)",
     {("POST", XSTS): (401, {"Identity": "0", "XErr": 2148916233, "Message": "", "Redirect": "https://start.ui.xboxlive.com/CreateAccount"})},
     False, None),
]


def run_case(name, override, refresh, expected):
    responses = dict(HAPPY)
    responses.update(override)
    with requests_mock.Mocker() as m:
        for (method, url), (status, body) in responses.items():
            m.register_uri(method, url, status_code=status, text=json.dumps(body))
        try:
            if refresh:
                result = mll.microsoft_account.complete_refresh("CLIENT_ID", None, None, "OLD_REFRESH_TOKEN")
            else:
                result = mll.microsoft_account.complete_login("CLIENT_ID", None, "http://localhost:8080/cb", "AUTH_CODE", None)
            outcome = f"returned profile name={result.get('name')!r}"
            ok = expected is None
        except Exception as e:  # noqa: BLE001
            outcome = f"raised {type(e).__module__}.{type(e).__name__}: {e!s:.120}"
            ok = expected is not None and isinstance(e, expected)
    verdict = "" if expected is None else ("  -> typed exception OK" if ok else "  -> NOT the typed exception")
    print(f"[{name}]\n    {outcome}{verdict}")


if __name__ == "__main__":
    print("minecraft-launcher-lib", mll.utils.get_library_version())
    for case in CASES:
        run_case(*case)
