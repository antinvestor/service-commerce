import 'package:antinvestor_ui_core/permissions/permission_guard.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../features/auth/data/auth_state_provider.dart';
import '../../features/auth/ui/login_page.dart';
import '../../features/auth/ui/splash_page.dart';
import '../../features/dashboard/dashboard_page.dart';
import '../../features/settings/settings_page.dart';
import '../auth/console_permissions.dart';
import '../auth/tenant_context_provider.dart';
import '../widgets/responsive_scaffold.dart';
import 'console_modules.dart';

export 'console_modules.dart';

/// Query parameter that carries the location requested before auth
/// resolved, so a fresh load of a deep link lands back on it.
const String kReturnToParam = 'from';

const Set<String> _authPaths = {
  '/splash',
  '/login',
  '/logout',
  '/auth/callback',
};

/// Returns [location] when it is a safe in-app destination to return to
/// after sign-in, or `null` for the dashboard, auth routes, and anything
/// that is not a same-origin absolute path.
String? sanitizeReturnTo(String? location) {
  if (location == null || location.isEmpty) return null;
  if (!location.startsWith('/') || location.startsWith('//')) return null;
  final uri = Uri.tryParse(location);
  if (uri == null || uri.hasScheme || uri.hasAuthority) return null;
  if (uri.path.contains(r'\')) return null;
  if (uri.path == '/' || _authPaths.contains(uri.path)) return null;
  return location;
}

String _withReturnTo(String path, String? returnTo) => returnTo == null
    ? path
    : Uri(path: path, queryParameters: {kReturnToParam: returnTo}).toString();

/// Auth-aware redirect decision, mirroring thesa's three-state pattern.
///
/// - **Loading**: auth is being determined → splash, remembering the
///   requested location in `?from=`.
/// - **Unauthenticated**: → /login, still remembering the location.
/// - **Authenticated**: away from /login, /auth/callback and /splash to
///   the remembered location, or `/` when there is none.
///
/// Returns `null` when no redirect is needed.
String? resolveAuthRedirect({
  required Uri uri,
  required bool isLoading,
  required bool isAuthenticated,
}) {
  final path = uri.path;
  final isLoginRoute = path == '/login';
  final isAuthCallback = path == '/auth/callback';
  final isSplash = path == '/splash';
  final returnTo = _authPaths.contains(path)
      ? sanitizeReturnTo(uri.queryParameters[kReturnToParam])
      : sanitizeReturnTo(uri.toString());

  // While auth is loading, send to splash unless already there or on the
  // callback route (which needs to complete the OAuth flow).
  if (isLoading) {
    if (isAuthCallback || isSplash) return null;
    return _withReturnTo('/splash', returnTo);
  }

  // Auth callback while unauthenticated — let it through so the OAuth
  // exchange can complete.
  if (isAuthCallback && !isAuthenticated) return null;

  // Unauthenticated user on any protected route → login.
  if (!isAuthenticated) {
    if (isLoginRoute) return null;
    return _withReturnTo('/login', returnTo);
  }

  // Authenticated user on login, callback, or splash → where they were
  // headed, else the dashboard.
  if (isLoginRoute || isAuthCallback || isSplash) return returnTo ?? '/';

  return null;
}

/// Creates the app router with auth-aware redirect logic; see
/// [resolveAuthRedirect].
GoRouter createAppRouter(Ref ref, {String initialLocation = '/'}) {
  return GoRouter(
    navigatorKey: GlobalKey<NavigatorState>(debugLabel: 'root'),
    initialLocation: initialLocation,
    redirect: (context, state) {
      // Handle logout — always process immediately.
      if (state.uri.path == '/logout') {
        ref.read(consoleAuthStateProvider.notifier).logout();
        return '/login';
      }

      final authState = ref.read(consoleAuthStateProvider);
      return resolveAuthRedirect(
        uri: state.uri,
        isLoading: authState.isLoading,
        isAuthenticated:
            authState.whenOrNull(data: (s) => s == AuthState.authenticated) ??
            false,
      );
    },
    routes: [
      GoRoute(
        path: '/splash',
        pageBuilder: (context, state) =>
            const NoTransitionPage(child: SplashPage()),
      ),
      GoRoute(
        path: '/login',
        pageBuilder: (context, state) =>
            const NoTransitionPage(child: LoginPage()),
      ),
      GoRoute(path: '/logout', redirect: (context, state) => '/login'),
      // Web OAuth redirect callback — shows splash while processing.
      GoRoute(
        path: '/auth/callback',
        pageBuilder: (context, state) =>
            const NoTransitionPage(child: SplashPage()),
      ),
      ShellRoute(
        builder: (context, state, child) {
          return ResponsiveScaffold(
            currentRoute: state.uri.toString(),
            onNavigate: (route) => context.go(route),
            child: RouteGate(location: state.uri.path, child: child),
          );
        },
        routes: [
          GoRoute(
            path: '/',
            pageBuilder: (context, state) =>
                const NoTransitionPage(child: DashboardPage()),
          ),
          GoRoute(
            path: '/settings',
            pageBuilder: (context, state) =>
                const NoTransitionPage(child: SettingsPage()),
          ),
          // Compose every domain-owned RouteModule. Tenant scope is
          // captured here; appRouterProvider rebuilds the router when it
          // changes.
          for (final module in buildConsoleModules(
            ref.read(tenantScopeProvider),
          ))
            ...module.buildRoutes(),
        ],
      ),
    ],
  );
}

/// Opens [child] only for a user holding a permission [location] needs
/// ([consoleRoutePermissions]); others see "Access denied". Routes that
/// need none open straight away.
class RouteGate extends StatelessWidget {
  const RouteGate({super.key, required this.location, required this.child});

  final String location;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final needed = consoleRoutePermissionsFor(location);
    if (needed.isEmpty) return child;
    return RoutePermissionGuard(permissions: needed, child: child);
  }
}

/// Remembers the router location across router rebuilds.
class _RouterLocationMemo {
  String? location;
}

final _routerLocationMemoProvider = Provider<_RouterLocationMemo>(
  (ref) => _RouterLocationMemo(),
);

/// Provider for the app router, reactive to auth + tenant-scope
/// transitions.
///
/// Route modules capture `shopId` / `propertyId` when their routes are
/// built, so the router is rebuilt whenever either changes (shops finish
/// loading, the operator switches shop). The current location is carried
/// over so the operator stays on the page they were on.
final appRouterProvider = Provider<GoRouter>((ref) {
  ref.watch(tenantScopeProvider.select((s) => (s.shopId, s.propertyId)));
  final memo = ref.watch(_routerLocationMemoProvider);
  final router = createAppRouter(ref, initialLocation: memo.location ?? '/');

  // Re-evaluate redirects when auth state changes.
  ref.listen(consoleAuthStateProvider, (previous, next) {
    router.refresh();
  });

  ref.onDispose(() {
    final uri = router.routerDelegate.currentConfiguration.uri;
    if (uri.path.isNotEmpty) memo.location = uri.toString();
    // The widget tree still holds the old router until the next frame.
    WidgetsBinding.instance.addPostFrameCallback((_) => router.dispose());
  });

  return router;
});
