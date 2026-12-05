package app.godregion.mobile.ui.screens

import android.os.Build
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.ExitTransition
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.hideFromAccessibility
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.repeatOnLifecycle
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.data.repo.ChatRepository
import app.godregion.mobile.ui.components.FloatingTabBar
import app.godregion.mobile.ui.components.liquidBackdrop
import app.godregion.mobile.ui.components.pageEnter
import app.godregion.mobile.ui.components.rememberLiquidBackdrop
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*

@Composable
fun ShellScreen(onSignedOut: () -> Unit) {
    val container = remember { AppGraph.require() }
    val openSchedule by app.godregion.mobile.ScheduleNavigation.request.collectAsStateWithLifecycle()
    val openDdl by app.godregion.mobile.DdlNavigation.request.collectAsStateWithLifecycle()
    val openUpdates by app.godregion.mobile.UpdateNavigation.request.collectAsStateWithLifecycle()
    val context = androidx.compose.ui.platform.LocalContext.current
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    var tab by rememberSaveable { mutableIntStateOf(0) }
    var requestedScheduleTab by rememberSaveable { mutableStateOf<Int?>(null) }
    var requestedScheduleMember by rememberSaveable { mutableStateOf<String?>(null) }
    var unread by remember { mutableIntStateOf(0) }
    var showSettings by rememberSaveable { mutableStateOf(false) }
    LaunchedEffect(openDdl) { if (openDdl != null) { showSettings = false; tab = 2 } }
    LaunchedEffect(openUpdates) { if (openUpdates > 0) { app.godregion.mobile.data.update.UpdateManager.get(context).check(); showSettings = true; app.godregion.mobile.UpdateNavigation.consume(openUpdates) } }
    LaunchedEffect(openSchedule) { if (openSchedule > 0) {
        showSettings = false; requestedScheduleMember = container.session.member()?.id; requestedScheduleTab = 0; tab = 1
        app.godregion.mobile.ScheduleNavigation.consume(openSchedule)
    } }
    val savedState = rememberSaveableStateHolder()
    val ime = WindowInsets.ime
    val density = LocalDensity.current
    val keyboardVisible by remember(ime, density) { derivedStateOf { ime.getBottom(density) > 0 } }
    // The gesture handle can sit over the page. Button navigation still needs
    // its own space, and the floating bar reserves the full safe tap area.
    val buttons = if (Build.VERSION.SDK_INT >= 29) WindowInsets.tappableElement else WindowInsets.navigationBars
    val buttonInset = with(density) { buttons.getBottom(density).toDp() }

    LaunchedEffect(lifecycle) {
        lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            withContext(Dispatchers.IO) {
                if (app.godregion.mobile.data.widget.ScheduleWidgetViews.ids(context).isNotEmpty()) {
                    app.godregion.mobile.data.widget.ScheduleWidgetWork.schedule(context, app.godregion.mobile.data.widget.ScheduleWidgetCoordinator.render(context))
                    app.godregion.mobile.data.widget.ScheduleWidgetWork.request(context)
                }
            }
            awaitCancellation()
        }
    }
    LaunchedEffect(lifecycle) {
        lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            container.ddl.restore()
            val timer = flow { while (true) { emit(Unit); delay(60_000) } }
            val hints = container.socket.hints.filter { it.entityType == "ddl" }.map { Unit }
            merge(timer, hints).conflate().collect {
                fetchResult { container.ddl.refresh() }
            }
        }
    }
    LaunchedEffect(lifecycle) {
        lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            while (true) {
                fetchResult { app.godregion.mobile.data.update.ReleaseReminders.check(context) }
                delay(5 * 60_000)
            }
        }
    }
    LaunchedEffect(Unit) {
        container.socket.connect(this)
        try { awaitCancellation() } finally { container.socket.disconnect() }
    }
    LaunchedEffect(Unit) {
        container.socket.hints.collect {
            // Chat/read-state endpoints are uncached; their hints must not
            // evict unrelated timetable reads on every message.
            if (it.entityType in setOf("schedule", "term", "member", "bell_schedule")) {
                app.godregion.mobile.data.widget.ScheduleWidgetWork.request(context, force = true)
            }
            if (it.entityType == "release") launch {
                fetchResult { app.godregion.mobile.data.update.ReleaseReminders.check(context, force = true) }
            }
            if (it.entityType !in setOf("chat_message", "read_state", "chat_read_state", "ddl", "release"))
                container.api.invalidateReads()
        }
    }
    LaunchedEffect(lifecycle) {
        lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            val timer = flow { while (true) { emit(Unit); delay(30_000) } }
            val hints = container.socket.hints.filter {
                it.entityType in setOf("chat_message", "chat_read_state", "read_state")
            }.map { Unit }
            merge(timer, hints).conflate().collect {
                fetchResult { ChatRepository(container.api).room() }.onSuccess {
                    unread = it.unreadCount.coerceIn(0, Int.MAX_VALUE.toLong()).toInt()
                }
            }
        }
    }
    BackHandler(enabled = showSettings || tab != 0) {
        if (showSettings) showSettings = false else tab = 0
    }
    NotificationPermissionPrompt()
    val pageColor = MaterialTheme.colorScheme.background
    AnimatedContent(
        targetState = showSettings,
        modifier = Modifier.fillMaxSize().background(pageColor).clipToBounds(),
        transitionSpec = { pageEnter(forward = targetState) togetherWith ExitTransition.None },
        label = "settings navigation",
    ) { settingsOpen ->
        if (settingsOpen) {
            UpdateScreen(onBack = { showSettings = false })
            return@AnimatedContent
        }
        val backdrop = rememberLiquidBackdrop()
        Scaffold(
            modifier = Modifier.imePadding(),
            containerColor = MaterialTheme.colorScheme.background,
            // No connection banner.
            //
            // It was reported as flicker, and it was: the strip appeared and
            // disappeared with every socket blip, shifting the whole page each time.
            // Connectivity state is not something the user acts on — the screens
            // already say what they can show ("部分内容暂未更新，已保留上次结果"), and
            // that message sits inside the content instead of over it.
            bottomBar = {
                if (!keyboardVisible) FloatingTabBar(tab, unread, backdrop) { tab = it }
            },
        ) { padding ->
            val direction = LocalLayoutDirection.current
            val systemBottom = if (keyboardVisible) 0.dp else minOf(buttonInset, padding.calculateBottomPadding())
            val pageInsets = PaddingValues(
                start = padding.calculateStartPadding(direction),
                top = padding.calculateTopPadding(),
                end = padding.calculateEndPadding(direction),
                bottom = systemBottom,
            )
            val bottomClearance = padding.calculateBottomPadding() - systemBottom
            AnimatedContent(
                targetState = tab,
                modifier = Modifier.fillMaxSize()
                    .liquidBackdrop(backdrop.takeUnless { keyboardVisible })
                    .padding(pageInsets).consumeWindowInsets(pageInsets).clipToBounds(),
                transitionSpec = {
                    pageEnter(forward = targetState > initialState) togetherWith ExitTransition.None
                },
                label = "main tab",
            ) { page ->
                val active = page == tab
                Box(Modifier.fillMaxSize().graphicsLayer().background(pageColor).then(
                    if (active) Modifier else Modifier.clearAndSetSemantics { hideFromAccessibility() }
                        .pointerInput(Unit) {
                            awaitPointerEventScope {
                                while (true) {
                                    awaitPointerEvent(PointerEventPass.Initial).changes.forEach { it.consume() }
                                }
                            }
                        },
                )) {
                    savedState.SaveableStateProvider(page) {
                        when (page) {
                            0 -> HomeScreen(onOpenSchedule = {
                                requestedScheduleMember = container.session.member()?.id
                                requestedScheduleTab = 0; tab = 1
                            }, onOpenMemberSchedule = { memberId ->
                                requestedScheduleMember = memberId
                                requestedScheduleTab = 0; tab = 1
                            },
                                onOpenAvailability = { requestedScheduleTab = 2; tab = 1 }, onOpenDdl = { tab = 2 },
                                onOpenChat = { tab = 3 }, onOpenSettings = { showSettings = true },
                                bottomContentPadding = bottomClearance)
                            1 -> ScheduleScreen(
                                requestedTab = requestedScheduleTab.takeIf { active },
                                requestedMemberId = requestedScheduleMember.takeIf { active },
                                onTabOpened = {
                                    requestedScheduleTab = null
                                    requestedScheduleMember = null
                                },
                                bottomContentPadding = bottomClearance,
                            )
                            2 -> DdlScreen(request = openDdl.takeIf { active }, onOpenSettings = { showSettings = true },
                                bottomContentPadding = bottomClearance)
                            else -> ChatScreen(bottomBarClearance = bottomClearance)
                        }
                    }
                }
            }
        }
    }
}
