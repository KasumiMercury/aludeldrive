use std::io::Write;
use std::process::ExitCode;
use std::sync::Arc;

use aludel_api::aludel::v1::{
    CreateFolderRequest, GetServerInfoRequest, Item, ItemKind, ItemServiceClient,
    ListChildrenRequest, ListSpacesRequest, ServerServiceClient, SessionServiceClient, Space,
    SpaceServiceClient, WhoAmIRequest,
};
use connectrpc::client::{ClientConfig, HttpClient};
use connectrpc::rustls;
use rustls_platform_verifier::ConfigVerifierExt;

const DEFAULT_SERVER: &str = "http://127.0.0.1:8080";
const TOKEN_ENV: &str = "ALUDEL_ACCESS_TOKEN";
const USAGE: &str = "usage: aludel-cli [--server URL] version|whoami|ls [PATH]|mkdir PATH";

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
        "ls" => {
            let path = rest.next().unwrap_or_default();
            if rest.next().is_some() {
                return Err(USAGE.to_string());
            }
            ls(&server, &path).await
        }
        "mkdir" => {
            let path = rest.next().ok_or(USAGE)?;
            if rest.next().is_some() {
                return Err(USAGE.to_string());
            }
            mkdir(&server, &path).await
        }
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
    let (http, config) = authenticated(server)?;
    let me = SessionServiceClient::new(http, config)
        .who_am_i(WhoAmIRequest::default())
        .await
        .map_err(|e| format!("WhoAmI: {}", error_chain(&e)))?
        .into_owned();

    println!("user {} {}", me.user.id, me.user.name);
    println!("device {} {}", me.device.id, me.device.name);
    Ok(())
}

async fn ls(server: &str, path: &str) -> Result<(), String> {
    let (client, space) = open_space(server).await?;
    let folder_id = resolve_folder(&client, &space, path).await?;

    let children = list_children(&client, &space.id, &folder_id).await?;
    let mut out = std::io::stdout().lock();
    for item in children {
        let suffix = if item.kind == ItemKind::ITEM_KIND_FOLDER {
            "/"
        } else {
            ""
        };
        writeln!(out, "{}{suffix}", item.name).map_err(|e| format!("write output: {e}"))?;
    }
    Ok(())
}

async fn mkdir(server: &str, path: &str) -> Result<(), String> {
    let trimmed = path.trim_end_matches('/');
    let (parent, name) = trimmed.rsplit_once('/').unwrap_or(("", trimmed));
    if name.is_empty() {
        return Err(format!("{path:?}: no folder name"));
    }

    let (client, space) = open_space(server).await?;
    let parent_id = resolve_folder(&client, &space, parent).await?;
    let item = client
        .create_folder(CreateFolderRequest {
            space_id: space.id,
            id: uuid::Uuid::now_v7().to_string(),
            parent_id,
            name: name.to_string(),
            ..Default::default()
        })
        .await
        .map_err(|e| format!("CreateFolder: {}", error_chain(&e)))?
        .into_owned()
        .item;
    if item.name != name {
        eprintln!("renamed {name:?} to {:?}", item.name);
    }
    Ok(())
}

async fn open_space(server: &str) -> Result<(ItemServiceClient<HttpClient>, Space), String> {
    let (http, config) = authenticated(server)?;
    let spaces = SpaceServiceClient::new(http.clone(), config.clone())
        .list_spaces(ListSpacesRequest::default())
        .await
        .map_err(|e| format!("ListSpaces: {}", error_chain(&e)))?
        .into_owned()
        .spaces;
    let [space] = <[Space; 1]>::try_from(spaces)
        .map_err(|spaces| format!("expected exactly one space, got {}", spaces.len()))?;
    Ok((ItemServiceClient::new(http, config), space))
}

async fn resolve_folder(
    client: &ItemServiceClient<HttpClient>,
    space: &Space,
    path: &str,
) -> Result<String, String> {
    let mut folder_id = space.root_item_id.clone();
    for name in path.split('/').filter(|name| !name.is_empty()) {
        let item = list_children(client, &space.id, &folder_id)
            .await?
            .into_iter()
            .find(|item| item.name == name)
            .ok_or_else(|| format!("{path}: not found"))?;
        if item.kind != ItemKind::ITEM_KIND_FOLDER {
            return Err(format!("{path}: not a folder"));
        }
        folder_id = item.id;
    }
    Ok(folder_id)
}

async fn list_children(
    client: &ItemServiceClient<HttpClient>,
    space_id: &str,
    parent_id: &str,
) -> Result<Vec<Item>, String> {
    let mut items = Vec::new();
    let mut page_token = String::new();
    loop {
        let page = client
            .list_children(ListChildrenRequest {
                space_id: space_id.to_string(),
                parent_id: parent_id.to_string(),
                page_token,
                ..Default::default()
            })
            .await
            .map_err(|e| format!("ListChildren: {}", error_chain(&e)))?
            .into_owned();
        items.extend(page.items);
        if page.next_page_token.is_empty() {
            return Ok(items);
        }
        page_token = page.next_page_token;
    }
}

fn authenticated(server: &str) -> Result<(HttpClient, ClientConfig), String> {
    let token = std::env::var(TOKEN_ENV).map_err(|e| format!("{TOKEN_ENV}: {e}"))?;
    let mut auth = http::HeaderValue::try_from(format!("Bearer {token}"))
        .map_err(|e| format!("{TOKEN_ENV}: {e}"))?;
    auth.set_sensitive(true);

    let uri = parse_uri(server)?;
    let http = http_client(&uri)?;
    let config = ClientConfig::new(uri).with_default_header(http::header::AUTHORIZATION, auth);
    Ok((http, config))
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
