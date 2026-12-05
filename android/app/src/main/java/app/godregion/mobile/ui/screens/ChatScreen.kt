package app.godregion.mobile.ui.screens

import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import app.godregion.mobile.ui.components.ShortMotionMillis
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import app.godregion.mobile.data.model.ChatMessage
import app.godregion.mobile.data.model.Member
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.ui.components.EmptyState
import app.godregion.mobile.ui.components.Fmt
import app.godregion.mobile.ui.components.InlineError
import app.godregion.mobile.ui.components.MemberAvatar
import app.godregion.mobile.ui.components.Tag
import app.godregion.mobile.ui.theme.AppTheme
import app.godregion.mobile.ui.theme.Spacing
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

import androidx.compose.runtime.saveable.rememberSaveable
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.flow.*

@OptIn(kotlinx.coroutines.FlowPreview::class)
@Composable
fun ChatScreen(bottomBarClearance: Dp) {
    val container = remember { AppGraph.require() }
    val me = container.session.member()
    val model: ChatViewModel = androidx.lifecycle.viewmodel.compose.viewModel(key = "chat-${me?.id}")
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val listState = rememberLazyListState()
    var following by rememberSaveable { mutableStateOf(true) }
    var jumpRequest by remember { mutableStateOf(0) }
    var composerHeight by remember { mutableIntStateOf(0) }
    val messageGap = 10.dp
    val overlayHeight = bottomBarClearance + with(LocalDensity.current) { composerHeight.toDp() }
    val messages = model.messages
    val pending = model.pending

    LaunchedEffect(lifecycle) {
        lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            launch {
                val timer = flow { while (true) { emit(Unit); delay(30_000) } }
                val events = container.socket.hints.filter {
                    it.entityType in setOf("chat_message", "read_state", "member")
                }.map { Unit }
                merge(timer, events).conflate().collect { model.refresh(container) }
            }
            launch {
                snapshotFlow {
                    val layout = listState.layoutInfo
                    val visibleBottom = layout.viewportEndOffset - layout.afterContentPadding
                    layout.visibleItemsInfo.asSequence()
                        .filter { it.offset < visibleBottom && it.offset + it.size > 0 }
                        .mapNotNull { item -> model.messages.firstOrNull { it.id == item.key }?.seq }
                        .maxOrNull() ?: 0L
                }.debounce(200).distinctUntilChanged().collect { seq ->
                    if (seq > 0) model.markVisibleRead(container, seq)
                }
            }
        }
    }
    LaunchedEffect(listState) {
        snapshotFlow {
            val atEnd = listState.layoutInfo.totalItemsCount > 0 && !listState.canScrollForward
            listState.isScrollInProgress to atEnd
        }
            .collect { (moving, atEnd) ->
                if (moving || atEnd) following = atEnd
            }
    }
    // Keyboard insets and composer growth both change the unobstructed viewport.
    LaunchedEffect(listState) {
        snapshotFlow {
            val layout = listState.layoutInfo
            layout.viewportSize.height - layout.afterContentPadding
        }.drop(1).collect {
            val count = listState.layoutInfo.totalItemsCount
            if (following && !listState.isScrollInProgress && count > 0) {
                listState.requestScrollToItem(count - 1)
            }
        }
    }
    LaunchedEffect(messages.lastOrNull()?.seq, pending.size, jumpRequest) {
        if (following && (messages.isNotEmpty() || pending.isNotEmpty())) {
            val last = messages.size + pending.size + (if (model.hasMore) 1 else 0) - 1
            listState.scrollToItem(last.coerceAtLeast(0))
        }
    }
    Surface(color = MaterialTheme.colorScheme.background, modifier = Modifier.fillMaxSize()) {
        Column(Modifier.fillMaxSize()) {
            Row(Modifier.fillMaxWidth().padding(horizontal = Spacing.page, vertical = 14.dp),
                horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Column {
                    Text("宿舍群聊", style = MaterialTheme.typography.headlineMedium)
                    Text("${model.members.size} 位成员", style = MaterialTheme.typography.bodyMedium,
                        color = AppTheme.colors.secondaryText)
                }
                Row(horizontalArrangement = Arrangement.spacedBy(3.dp)) {
                    // The header shows avatars without names, so each one has to
                    // carry the name itself or the row announces bare initials.
                    model.members.take(4).forEach {
                        MemberAvatar(it.displayName, it.id, 26.dp,
                            avatarMediaId = it.avatarMediaId,
                            contentDescription = it.displayName)
                    }
                }
            }
            if (model.error.isNotEmpty()) Row(Modifier.padding(horizontal = Spacing.page), verticalAlignment = Alignment.CenterVertically) {
                InlineError(model.error, Modifier.weight(1f))
                TextButton(onClick = { model.refresh(container) }) { Text("重试") }
            }
            Box(Modifier.weight(1f).fillMaxWidth()) {
                if (messages.isEmpty() && pending.isEmpty()) {
                    Box(Modifier.fillMaxSize().padding(bottom = overlayHeight), contentAlignment = Alignment.Center) {
                        if (model.loading) {
                            CircularProgressIndicator()
                        } else {
                            EmptyState("还没有消息", "这里是你们的日常，发条消息聊聊。")
                        }
                    }
                } else {
                    LazyColumn(
                        state = listState,
                        modifier = Modifier.fillMaxSize(),
                        contentPadding = PaddingValues(
                            start = Spacing.page,
                            end = Spacing.page,
                            top = messageGap,
                            bottom = overlayHeight + messageGap,
                        ),
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        if (model.hasMore) item(key = "load-history") {
                            TextButton(onClick = { model.loadOlder(container) }, modifier = Modifier.fillMaxWidth(), enabled = !model.loadingMore) {
                                Text(if (model.loadingMore) "读取中…" else "加载更早的消息")
                            }
                        }
                        items(messages, key = { it.id }) { message ->
                            val entrance = if (following && pending.isEmpty() && message.id == messages.lastOrNull()?.id)
                                Modifier.animateItem(fadeInSpec = tween(ShortMotionMillis), placementSpec = null, fadeOutSpec = null)
                            else Modifier
                            Box(entrance) { MessageRow(message, model.members, me?.id ?: "", model.room.readStates) }
                        }
                        items(pending, key = { it.clientId }) { draft ->
                            Box(Modifier.animateItem(fadeInSpec = tween(ShortMotionMillis), placementSpec = null, fadeOutSpec = null)) {
                                PendingRow(draft) { model.send(container, draft.clientId) }
                            }
                        }
                    }
                }
                val showJump = !following && listState.canScrollForward
                androidx.compose.animation.AnimatedVisibility(
                    visible = showJump,
                    modifier = Modifier.align(Alignment.BottomEnd)
                        .padding(end = Spacing.page, bottom = overlayHeight + messageGap),
                    enter = fadeIn(tween(ShortMotionMillis)) + slideInVertically(tween(ShortMotionMillis)) { it / 4 },
                    exit = fadeOut(tween(ShortMotionMillis)) + slideOutVertically(tween(ShortMotionMillis)) { it / 4 },
                ) {
                    androidx.compose.material3.FilledTonalButton(
                        onClick = { following = true; jumpRequest++ },
                        enabled = showJump,
                    ) { Text("回到最新消息") }
                }
                ChatComposer(
                    text = model.input,
                    onTextChange = { model.input = it.take(4000) },
                    onSend = { following = true; jumpRequest++; model.send(container) },
                    modifier = Modifier.align(Alignment.BottomCenter)
                        .padding(bottom = bottomBarClearance)
                        .onSizeChanged { composerHeight = it.height }
                        .padding(horizontal = Spacing.page, vertical = 8.dp),
                )
            }
        }
    }
}

@Composable
private fun ChatComposer(text: String, onTextChange: (String) -> Unit, onSend: () -> Unit, modifier: Modifier) {
    val colors = MaterialTheme.colorScheme
    Surface(
        modifier = modifier.widthIn(max = 560.dp).fillMaxWidth(),
        shape = RoundedCornerShape(28.dp),
        color = colors.surface.copy(alpha = 0.95f),
        border = BorderStroke(1.dp, colors.outlineVariant.copy(alpha = 0.75f)),
        shadowElevation = 4.dp,
    ) {
        Row(
            Modifier.padding(end = 5.dp, bottom = 2.dp),
            verticalAlignment = Alignment.Bottom,
        ) {
            TextField(
                value = text,
                onValueChange = onTextChange,
                placeholder = { Text("输入消息…") },
                modifier = Modifier.weight(1f),
                maxLines = 4,
                colors = TextFieldDefaults.colors(
                    focusedContainerColor = Color.Transparent,
                    unfocusedContainerColor = Color.Transparent,
                    focusedIndicatorColor = Color.Transparent,
                    unfocusedIndicatorColor = Color.Transparent,
                ),
            )
            IconButton(
                onClick = onSend,
                enabled = text.isNotBlank(),
                modifier = Modifier.padding(bottom = 2.dp),
                colors = IconButtonDefaults.iconButtonColors(contentColor = colors.primary),
            ) {
                Icon(Icons.AutoMirrored.Filled.Send, "发送")
            }
        }
    }
}

@Composable
private fun MessageRow(msg: ChatMessage, members: List<Member>, meId: String, readStates: Map<String, Long>) {
    val mine = msg.authorId == meId

    if (msg.recalled) {
        // A recall keeps its place in the timeline rather than vanishing.
        Text(
            text = if (msg.removedBy.isNotEmpty() && msg.removedBy != msg.authorId)
                "该消息已被管理员移除" else "消息已撤回或移除",
            style = MaterialTheme.typography.labelSmall,
            color = AppTheme.colors.secondaryText,
            textAlign = TextAlign.Center,
            modifier = Modifier.fillMaxWidth().padding(vertical = Spacing.xs),
        )
        return
    }

    if (msg.kind == "SYSTEM") {
        Text(
            text = msg.text,
            style = MaterialTheme.typography.labelSmall,
            color = AppTheme.colors.secondaryText,
            textAlign = TextAlign.Center,
            modifier = Modifier.fillMaxWidth().padding(vertical = Spacing.xs),
        )
        return
    }

    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = if (mine) Arrangement.End else Arrangement.Start,
    ) {
        if (!mine) {
            MemberAvatar(msg.authorName.ifBlank { "?" }, msg.authorId, size = 32.dp,
                avatarMediaId = members.firstOrNull { it.id == msg.authorId }?.avatarMediaId.orEmpty())
            Spacer(Modifier.size(Spacing.sm))
        }
        Column(
            horizontalAlignment = if (mine) Alignment.End else Alignment.Start,
            modifier = Modifier.widthIn(max = 280.dp),
        ) {
            if (!mine) {
                Text(
                    msg.authorName,
                    style = MaterialTheme.typography.labelSmall,
                    color = AppTheme.colors.secondaryText,
                )
            }
            Surface(
                shape = RoundedCornerShape(16.dp),
                color = if (mine) MaterialTheme.colorScheme.primaryContainer
                else MaterialTheme.colorScheme.surface,
                border = if (mine) null
                else androidx.compose.foundation.BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
            ) {
                Column(Modifier.padding(horizontal = Spacing.md, vertical = Spacing.sm)) {
                    when (msg.kind) {
                        "IMAGE" -> Text(
                            "［图片 ${msg.mediaIds.size} 张］",
                            style = MaterialTheme.typography.bodyLarge,
                        )
                        "FILE" -> Text("［文件］", style = MaterialTheme.typography.bodyLarge)
                        "VOICE" -> Text("［语音消息］", style = MaterialTheme.typography.bodyLarge)
                        else -> Text(msg.text, style = MaterialTheme.typography.bodyLarge)
                    }
                }
            }
            Text(
                Fmt.isoTime(msg.sentAt) + if (mine) " · ${members.count { it.id != meId && (readStates[it.id] ?: 0L) >= msg.seq }}/${members.count { it.id != meId }} 已读" else "",
                style = MaterialTheme.typography.labelSmall,
                color = AppTheme.colors.secondaryText,
            )
        }
    }
}

@Composable
private fun PendingRow(p: PendingMessage, onRetry: () -> Unit) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.End,
    ) {
        Column(horizontalAlignment = Alignment.End, modifier = Modifier.widthIn(max = 280.dp)) {
            Surface(
                shape = RoundedCornerShape(16.dp),
                color = MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.55f),
            ) {
                Text(
                    p.text,
                    style = MaterialTheme.typography.bodyLarge,
                    modifier = Modifier.padding(horizontal = Spacing.md, vertical = Spacing.sm),
                )
            }
            if (p.failed) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Tag("发送失败", MaterialTheme.colorScheme.errorContainer, MaterialTheme.colorScheme.error)
                    TextButton(onClick = onRetry) { Text("重试") }
                }
            } else {
                Text(
                    "待发送…",
                    style = MaterialTheme.typography.labelSmall,
                    color = AppTheme.colors.secondaryText,
                )
            }
        }
    }
}

