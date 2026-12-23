use std::process::ExitCode;
use std::sync::Arc;

use aludel_api::aludel::v1::{
    GetServerInfoRequest, ServerServiceClient, SessionServiceClient, WhoAmIRequest,
};
use connectrpc::client::{ClientConfig, HttpClient};
use connectrpc::rustls;
use rustls_platform_verifier::ConfigVerifierExt;

const DEFAULT_SERVER: &str = "http://127.0.0.1:8080";
const TOKEN_ENV: &str = "ALUDEL_ACCESS_TOKEN";
const USAGE: &str = "usage: aludel-cli [--server URL] version|whoami";

#[tokio::main]
async fn main() -> ExitCode {
    match run(std::env::args().skip(1).collect()).await {
        Ok(()) => ExitCode::SUCCESS,
        Err(err) => {
            eprintln!("aludel-cli: {err}");
            ExitCode::FAILURE
        }
    }
}

async fn run(args: Vec<String>) -> Result<(), String> {
    let mut server = DEFAULT_SERVER.to_string();
    let mut rest = args.into_iter();
    let command = loop {
        match rest.next().as_deref() {
            Some("--server") => server = rest.next().ok_or(USAGE)?,
            Some(cmd) => break cmd.to_string(),
            None => return Err(USAGE.to_string()),
        }
    };

    match command.as_str() {
        "version" => version(&server).await,
        "whoami" => whoami(&server).await,
        _ => Err(format!("unknown command {command:?}\n{USAGE}")),
    }
}

async fn version(server: &str) -> Result<(), String> {
    let uri = parse_uri(server)?;
    let client = ServerServiceClient::new(http_client(&uri)?, ClientConfig::new(uri));
    let info = client
        .get_server_info(GetServerInfoRequest::default())
        .await
        .map_err(|e| format!("GetServerInfo: {}", error_chain(&e)))?
        .into_owned();

    let client_version = env!("CARGO_PKG_VERSION");
    println!("client {client_version}");
    println!("server {}", info.version);
    if info.version != client_version {
        eprintln!("warning: client and server versions differ; update to the same version");
    }
    Ok(())
}

async fn whoami(server: &str) -> Result<(), String> {
    let token = std::env::var(TOKEN_ENV).map_err(|e| format!("{TOKEN_ENV}: {e}"))?;
    let mut auth = http::HeaderValue::try_from(format!("Bearer {token}"))
        .map_err(|e| format!("{TOKEN_ENV}: {e}"))?;
    auth.set_sensitive(true);

    let uri = parse_uri(server)?;
    let config =
        ClientConfig::new(uri.clone()).with_default_header(http::header::AUTHORIZATION, auth);
    let me = SessionServiceClient::new(http_client(&uri)?, config)
        .who_am_i(WhoAmIRequest::default())
        .await
        .map_err(|e| format!("WhoAmI: {}", error_chain(&e)))?
        .into_owned();

    println!("user {} {}", me.user.id, me.user.name);
    println!("device {} {}", me.device.id, me.device.name);
    Ok(())
}

fn parse_uri(server: &str) -> Result<http::Uri, String> {
    server
        .parse()
        .map_err(|e| format!("invalid server URL {server:?}: {e}"))
}

fn http_client(uri: &http::Uri) -> Result<HttpClient, String> {
    match uri.scheme_str() {
        Some("https") => {
            let tls = rustls::ClientConfig::with_platform_verifier()
                .map_err(|e| format!("TLS setup: {e}"))?;
            Ok(HttpClient::with_tls(Arc::new(tls)))
        }
        Some("http") => Ok(HttpClient::plaintext()),
        _ => Err(format!(
            "server URL must start with http:// or https://: {uri}"
        )),
    }
}

fn error_chain(err: &dyn std::error::Error) -> String {
    let mut msg = err.to_string();
    let mut source = err.source();
    while let Some(cause) = source {
        msg.push_str(": ");
        msg.push_str(&cause.to_string());
        source = cause.source();
    }
    msg
}
